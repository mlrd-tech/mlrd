// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package mysql

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"runtime/debug"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/mlrd-tech/mlrd/db"
	"github.com/mlrd-tech/mlrd/ddb"
	merr "github.com/mlrd-tech/mlrd/errors"
	"github.com/mlrd-tech/mlrd/expr"
	"github.com/mlrd-tech/mlrd/limit"
	"github.com/mlrd-tech/mlrd/metrics"
	"github.com/mlrd-tech/mlrd/mlog"
	"github.com/mlrd-tech/mlrd/store"
)

func (s *Store) GetOne(ctx context.Context, input *ddb.GetItemInput) (ddb.Item, merr.Error) {
	var t0 time.Time
	if input.Rec {
		t0 = time.Now()
		defer func() {
			s.tm.Record(metrics.TSQLReadRow, time.Since(t0).Microseconds())
		}()
	}
	return s.getOne(ctx, input.Key, input.Projection)
}

func (s *Store) getOne(ctx context.Context, key ddb.Item, proj *ddb.Projection) (ddb.Item, merr.Error) {
	s.tm.Inc2(metrics.SQLRead, metrics.SQLReadRow)

	item := ddb.Item{}
	var q string
	var qerr error
	if proj == nil {
		q = s.queryGetOne
		var bytes json.RawMessage
		qerr = s.db.QueryRowContext(ctx, q, s.ddb.PrimaryKeyValues(key)...).Scan(&bytes)
		if qerr != nil {
			goto QUERY_ERR
		}
		if err := json.Unmarshal(bytes, &item); err != nil {
			return nil, merr.DecodeRow(err, s.tableName, "getOne", item)
		}
	} else {
		cols, vs, err := proj.Prepare(item, s.k2c)
		if err != nil {
			return nil, merr.ErrExpr{
				Type: expr.PROJ,
				Err:  fmt.Errorf("Project.Prepare: %w", err),
			}
		}
		a := scanners(vs)
		q = "SELECT " + cols + " " + s.fromWhere
		qerr = s.db.QueryRowContext(ctx, q, s.ddb.PrimaryKeyValues(key)...).Scan(a...)
	}

QUERY_ERR:
	if qerr != nil {
		if qerr == sql.ErrNoRows {
			s.tm.Inc(metrics.SQLReadRowNop)
			return nil, nil
		}
		return nil, merr.ErrQuery{Err: qerr, Query: q}
	}

	if proj != nil {
		item.Prune() // remove projected attributes that didn't exist
	}

	return item, nil
}

func (s *Store) GetMany(ctx context.Context, b *ddb.BatchItems, p store.Parallel) ([]ddb.Item, []ddb.Item, merr.Error) {
	var t0 time.Time
	if b.Rec {
		t0 = time.Now()
		defer func() {
			s.tm.Record(metrics.TSQLReadSet, time.Since(t0).Microseconds())
		}()
	}

	if s.my.Sharded {
		// When sharded, each key must be executed as an individual SELECT so
		// each query is routed to the correct shard. Prepared statements won't
		// work either because those don't span shards.
		return s.getManySharded(ctx, b, p)
	}

	// ----------------------------------------------------------------------

	// On a single db instance, all keys can be combined into a single query
	// that fetches whichever keys exist.
	var scan rowScanFunc
	var cols string
	if b.Projection == nil {
		cols = scanItemCols
		scan = s.scanPrimaryKey
	} else {
		var err merr.Error
		scan, cols, err = s.projectionScan(s.idx[PRIMARY_KEY], b.Projection)
		if err != nil {
			return nil, nil, err
		}
	}

	// Add "(pk=?) [OR (pk=?)...]" clauses for each item
	pk := s.ddb.PrimaryKeyClause()
	keyParts := 1
	if s.ddb.PrimaryKey.SkName != "" {
		keyParts = 2
	}
	vals := make([]any, 0, len(b.Keys)*keyParts)
	vals = append(vals, s.ddb.PrimaryKeyValues(b.Keys[0])...)
	q := `SELECT ` + cols + ` FROM ` + s.tbl.Name + ` WHERE ` + pk // 1st item
	for n := range b.Keys[1:] {
		q += " OR " + pk
		vals = append(vals, s.ddb.PrimaryKeyValues(b.Keys[n+1])...) // 2nd+ query vals
	}

	// -- Execute -----------------------------------------------------------

	s.tm.Inc2(metrics.SQLRead, metrics.SQLReadSet)

	rows, err := s.db.QueryContext(ctx, q, vals...)
	if err != nil {
		return nil, nil, merr.ErrQuery{Err: err, Query: q}
	}
	defer rows.Close()

	items := make([]ddb.Item, 0, len(b.Keys))
	read := make([]ddb.Item, 0, len(b.Keys))
	var rerr merr.Error
	for rows.Next() {
		item, key, _, err := scan(rows)
		if err != nil {
			rerr = merr.ErrQuery{Err: err}
			break
		}
		items = append(items, item)
		read = append(read, key)
	}
	if err := rows.Err(); err != nil {
		rerr = merr.ErrQuery{Err: err}
	}

	if rerr != nil {
		mlog.Error(mlog.TABLE, s.tableName, "mysql.GetMany: %s: read %d of %d items", rerr, len(read), len(b.Keys))

		// No items read -> complete read failure. Docs say at least 1 item
		// must be read for partial results (i.e. UnprocessedKeys/redo).
		if len(items) == 0 {
			return nil, nil, rerr
		}

		// Partial read, figure out which items were not read. And remember:
		// rows read are not ordered.
		var redo []ddb.Item
	KEYS:
		for _, k := range b.Keys {
			for _, r := range read {
				// Same primary key values -> key was read
				if s.ddb.Same(k, r) {
					continue KEYS
				}
			}
			redo = append(redo, k) // k not read (not in items)
		}
		return items, redo, nil
	}

	return items, nil, nil
}

func (s *Store) getManySharded(ctx context.Context, b *ddb.BatchItems, p store.Parallel) ([]ddb.Item, []ddb.Item, merr.Error) {
	// Projection must be pre-prepared to avoid data race
	if b.Projection != nil {
		var err error
		_, _, err = b.Projection.Prepare(ddb.Item{}, s.k2c)
		if err != nil {
			return nil, nil, merr.ErrExpr{
				Type: expr.PROJ,
				Err:  fmt.Errorf("Projection.Prepare: %w", err),
			}
		}
	}

	var items store.Slice[ddb.Item] // thread-safe []ddb.Item
	var redo store.Slice[ddb.Item]
	timeout := &atomic.Bool{}
	for i := range b.Keys {
		p.Next()
		if timeout.Load() {
			redo.Append(b.Keys[i:]...)
			p.Done()
			break
		}
		go func() {
			defer func() {
				if err := recover(); err != nil {
					s.tm.Inc(metrics.Panic)
					mlog.Error(mlog.SQL, s.tableName, "PANIC: mysql.Store.getManySharded: %v: %s", err, debug.Stack())
					redo.Append(b.Keys[i])
				}
				p.Done()
			}()

			item, err := s.getOne(ctx, b.Keys[i], b.Projection)
			if err != nil {
				mlog.Warn(mlog.SQL, s.tableName, "SQL GetMany (%d/%d) error: %s", i+1, len(b.Keys), err)
				timeout.Store(ctx.Err() != nil)
				redo.Append(b.Keys[i])
			}
			if item != nil {
				items.Append(item)
			}
		}()
	}
	p.Wait()
	return items.Slice(), redo.Slice(), nil
}

// baseQuery builds a query for Select. All idents and JSON paths must be quoted
// and escaped.
type baseQuery struct {
	tableName   string
	idx         db.Index
	cols        string
	keyCond     string // params
	filter      string // params
	startKey    bool   // params
	walk        string // index asc/desc clause
	nKeyVals    int    // number of key values in walk
	sparse      string // GSI
	orderBy     string
	params      []any
	forwardScan bool
}

func (b *baseQuery) Query(startKey ddb.Item, limit int) string {
	// Paginate/chunk/walk the index
	if startKey != nil {
		if b.startKey {
			// Called again--almost certainly for the MRQ--but previous
			// query also had a start key, so the walk clause is already
			// set and params already has space for the values: keyValCount
			startVals := b.idx.Values(startKey, true) // true = +primary key
			copy(b.params[b.nKeyVals:], startVals)
		} else {
			b.startKey = true
			b.walk = b.idx.Walk(!b.forwardScan)
			startVals := b.idx.Values(startKey, true) // true = +primary key
			b.nKeyVals = len(startVals)
			b.params = append(b.params, startVals...)
		}
	}
	q := "SELECT " + b.cols + " FROM " + b.tableName + " FORCE INDEX (" + b.idx.Name + ")"

	if b.keyCond != "" || b.filter != "" || b.sparse != "" || b.walk != "" {
		q += " WHERE "
		and := false
		if b.keyCond != "" {
			q += "/*k*/ (" + b.keyCond + ")"
			and = true
		}
		if b.filter != "" {
			if and {
				q += " AND "
			}
			q += "/*f*/ (" + b.filter + ")"
			and = true
		}
		if b.sparse != "" {
			if and {
				q += " AND "
			}
			q += "/*s*/ (" + b.sparse + ")"
			and = true
		}

		// ~~ MUST BE LAST ~~
		// Because the key values (startKey) can change, which changes params
		if b.walk != "" {
			if and {
				q += " AND "
			}
			q += "/*w*/ (" + b.walk + ")"
		}
	}
	q += " ORDER BY " + b.orderBy + " LIMIT " + strconv.Itoa(limit)
	return q
}

const (
	tableScan  byte = 1 // [],     Item{*}
	indexScan  byte = 2 // [],     Item{<keys>, [projected]}
	projection byte = 3 // [keys], Item{a1, ..., aN}
	count      byte = 4
)

type rowScanFunc func(rows *sql.Rows) (ddb.Item, ddb.Item, int64, error)

func (s *Store) Select(ctx context.Context, sq *ddb.Select) (store.ResultSet, merr.Error) {
	var t0 time.Time
	if sq.Rec {
		t0 = time.Now()
		defer func() {
			s.tm.Record(metrics.TSQLScan, time.Since(t0).Microseconds())
		}()
	}

	var res store.ResultSet

	mset := make([]metrics.CounterType, 0, 7)
	mset = append(mset, metrics.SQLRead, metrics.SQLScan)

	// Query and Scan always walk an index: primary key by default or a
	// secondary index (input.IndexName). Since all indexes have a projection,
	// that's the first set of SELECT columns needed to make LastEvaluatedKey.
	idx := s.idx[PRIMARY_KEY]
	if sq.IndexName != "" {
		// API should have validated but do it again for tests
		var ok bool
		idx, ok = s.idx[sq.IndexName]
		if !ok {
			return res, merr.ErrInternal{
				Subsys: mlog.SQL,
				Msg:    fmt.Sprintf("unknown index: %s (API did not validate index)", sq.IndexName),
			}
		}
		mset = append(mset, metrics.SQLScanIndex)
	}

	b := baseQuery{
		tableName: s.tbl.Name,
		idx:       idx,
	}

	// GSI are sparse: an item doesn't have to include its attributes. But
	// since MySQL doesn't have sparse indexes, these items still exist in
	// the index but with pk=NULL and/or sk=NULL. To be in a GSI, the item
	// must define all key attribs.
	if idx.PrimaryKey != nil {
		b.sparse = idx.PkCol + " IS NOT NULL"
		if idx.SkCol != "" {
			b.sparse += " AND " + idx.SkCol + " IS NOT NULL"
		}
	}

	// There are various combinations of Select, IndexName, and Projection
	// but all reduce to 1 of 4 scan types: table, index, projection, or COUNT.
	// Since Scan/Query must always include the full index (i.e. all attribs/
	// cols) to set LastEvaluatedKey, each method must ensure all index cols
	// are selected. For table and index scans, this happens automatically
	// because secondary indexes include the primary key--so just use the
	// existing index projection. Problem is projection scan: it might not
	// include any index attribs. Solution: index projection + projection.
	// Former is last key and latter is returned item exactly as requested.
	// Consequently, if projection happens to include any index attribs,
	// duplicate data is returned, but this accepted because it's far more
	// simple and robust than merging and de-duping the two projections.
	// For example, if projection has some idx attribs but not others, this
	// code would have to remove the extra idx attribs from the item, else
	// user would get more than the requested projection. -- Note: internal
	// error here because ddb.Select.ParseExpressions should have validated
	// this already.
	var scanType byte
	var idxProjection *ddb.Projection
	switch sq.Select {
	case ddb.SELECT_ALL_ATTRIBUTES:
		scanType = tableScan
	case ddb.SELECT_PROJECTED_ATTRIBUTES:
		scanType = indexScan // default
		idxProjection = idx.Idx.Projection

		// "If the index is configured to project all attributes, this return
		// value is equivalent to specifying ALL_ATTRIBUTES."
		if strings.ToUpper(idx.Idx.Project) == ddb.INDEX_PROJECT_ALL {
			scanType = tableScan
			// idxProjection ignored
		}
	case ddb.SELECT_SPECIFIC_ATTRIBUTES:
		if sq.Projection == nil {
			return res, merr.Internal(fmt.Errorf("mysql.Select: SPECIFIC_ATTRIBUTES without projection"), mlog.SQL, s.tableName)
		}
		scanType = projection
	case ddb.SELECT_COUNT:
		b.cols = "COUNT(*)"
		mset = append(mset, metrics.SQLScanCount)
		scanType = count
	default:
		// Shouldn't happen, means API validation failed/bug
		return res, merr.Internal(fmt.Errorf("mysql.Select: invalid Select: %s", sq.Select), mlog.SQL, s.tableName)
	}

	var scan rowScanFunc
	switch scanType {
	case tableScan:
		b.cols = scanItemCols
		if idx.PrimaryKey == nil {
			scan = s.scanPrimaryKey
		} else {
			scan = s.scanIndex(idx)
		}
	case indexScan:
		var err error
		b.cols, _, err = idxProjection.Prepare(ddb.Item{}, s.k2c)
		if err != nil {
			return res, merr.ErrExpr{
				Type: expr.PROJ,
				Err:  fmt.Errorf("Projection.Prepare: %w", err),
			}
		}
		scan = func(rows *sql.Rows) (ddb.Item, ddb.Item, int64, error) {
			item := ddb.Item{}
			_, vs, err := idxProjection.Prepare(item, s.k2c)
			if err != nil {
				return nil, nil, 0, merr.ErrExpr{
					Type: expr.PROJ,
					Err:  fmt.Errorf("Projection.Prepare: %w", err),
				}
			}
			a := scanners(vs)
			if err := rows.Scan(a...); err != nil {
				return nil, nil, 0, err
			}
			var size int64
			for i := range vs {
				size += int64(vs[i].Len + len(vs[i].A) + 6)
				// |1__A__234_______vs[i].Len______56|
				// |"Title": {"S": "Precious Time"}, |
			}
			return item, idx.Idx.AsKey(item), size, nil
		}
	case projection:
		f, cols, err := s.projectionScan(idx, sq.Projection)
		if err != nil {
			return res, err
		}
		scan = f
		b.cols = cols
	case count:
		// nothing to do here, just don't let it panic
	default:
		panic("invalid scan type")
	}

	// For Query, a key condition expression is required. (The docs say
	// "Required: no", but that's either a typo or because user can specify
	// legacy KeyConditions param.) The key can be the primary key or
	// a secondary index--doesn't matter which because they're all just
	// indexes with either a partition key and (optionally) a sort key.
	if sq.KeyCond != nil {
		where, vals, err := SQLCondition(sq.KeyCond, sq, s.k2c, s.storage.Number)
		if err != nil {
			return res, merr.ErrExpr{
				SQL:  true,
				Type: expr.KEY,
				Expr: sq.KeyCond.Expr,
				Err:  err,
			}
		}
		b.keyCond = where
		b.params = vals
		mset = append(mset, metrics.SQLScanKeyCond)
	}

	// Parse filter expression (WHERE clause). This is optional; it's valid
	// for the query to have only a key condition expression.
	if sq.Filter != nil {
		condSQL, condParams, err := SQLCondition(sq.Filter, sq, s.k2c, s.storage.Number)
		if err != nil {
			return res, merr.ErrExpr{
				SQL:  true,
				Type: expr.FILTER,
				Expr: sq.Filter.Expr,
				Err:  err,
			}
		}
		b.filter = condSQL
		b.params = append(b.params, condParams...)
		mset = append(mset, metrics.SQLScanFilter)
	}

	// Query results always sorted by sort key; Scan results are not sorted
	// idx.Columns fields are quoted and escaped in Index.Parse.
	b.forwardScan = sq.ScanIndexForward == nil || *sq.ScanIndexForward == true
	if b.forwardScan {
		b.orderBy = b.idx.ASC
	} else {
		b.orderBy = b.idx.DESC
	}

	// Always limit because in DDB limit is N _or_ 1 MB. So if limit=0,
	// then default to pre-calculated limit for configured scan size bytes,
	// which was set by TableSize (called by Init).
	limitN := sq.Limit
	if limitN < 1 {
		limitN = int(s.scanLimit)
	}

	if sq.ExclusiveStartKey != nil {
		mset = append(mset, metrics.SQLScanNextPage)
	}

	// Built SELECT statement. Limit+1 checks for more rows (+1).
	q := b.Query(sq.ExclusiveStartKey, limitN+1)

	// -- Execute -----------------------------------------------------------

	s.tm.IncSet(mset...)

	// SELECT COUNT(*) and return, or...
	if sq.Select == ddb.SELECT_COUNT {
		err := s.db.QueryRowContext(ctx, q, b.params...).Scan(&res.Count)
		if err != nil {
			return res, merr.ErrQuery{Err: err, Query: q}
		}
		return res, nil
	}

	rows, err := s.db.QueryContext(ctx, q, b.params...)
	if err != nil {
		return res, merr.ErrQuery{Err: err, Query: q}
	}
	defer rows.Close()

	var bytesLeft int64
	if sq.Scan {
		bytesLeft = s.limit.Get(limit.ScanSize)
	} else {
		bytesLeft = s.limit.Get(limit.QuerySize)
	}
	items := make([]ddb.Item, 0, max(1, limitN/4)) // optimistically alloc 1/4 of limit
	rowCnt := 0
	more := false
	var lastKey ddb.Item
	for rows.Next() {
		// If rowCnt = LIMIT then it was reached on _previous_ loop iter
		// because rowCnt is incremented after this block. Therefore, this
		// iter is first row of next page: LIMIT+1. If limit not reached,
		// bytesLeft notwithstanding, then `more` stays false and lastKey
		// is removed later.
		//
		// Wrt bytesLeft, since rowCnt++ after this, at least 1 row is always
		// returned.
		if rowCnt == limitN || bytesLeft <= 0 {
			more = true
			break
		}

		item, key, size, err := scan(rows)
		if err != nil {
			return res, merr.ErrQuery{Err: err}
		}
		rowCnt += 1

		// Row within page (< LIMIT) and max size -> save item
		items = append(items, item)
		lastKey = key
		bytesLeft -= size
	}
	if err := rows.Err(); err != nil {
		return res, merr.ErrQuery{Err: err, Query: q}
	}

	if !more {
		lastKey = nil
	}

	res.Items = items
	res.LastKey = lastKey
	res.Count = len(res.Items)

	if len(items) == 0 {
		s.tm.Inc(metrics.SQLScanNop)
	}

	return res, nil
}

func (s *Store) projectionScan(idx db.Index, proj *ddb.Projection) (rowScanFunc, string, merr.Error) {
	idxAttribs, idxCols, idxVals := idx.Scanners()

	// Projection must be pre-prepared to avoid data race
	projCols, projVals, err := proj.Prepare(ddb.Item{}, s.k2c)
	if err != nil {
		return nil, "", merr.ErrExpr{
			Type: expr.PROJ,
			Err:  fmt.Errorf("Projection.Prepare: %w", err),
		}
	}

	cols := strings.Join(idxCols, ", ") + ", " + projCols

	vs := make([]any, len(idxVals)+len(projVals))
	for i := range idxVals {
		vs[i] = &idxVals[i]
	}
	idxValsOffset := len(idxVals)

	f := func(rows *sql.Rows) (ddb.Item, ddb.Item, int64, error) {
		item := ddb.Item{} // var item ddb.Item makes ddb.ValueScanner block on `(*s.p)[s.A] = v`
		_, projVals, _ := proj.Prepare(item, s.k2c)

		for i := range projVals {
			vs[idxValsOffset+i] = &projVals[i]
		}

		if err := rows.Scan(vs...); err != nil {
			return nil, nil, 0, err
		}

		var size int64
		for _, p := range projVals {
			size += int64(p.Len + len(p.A) + 6)
		}
		item.Prune() // remove projected attributes that didn't exist

		// Convert key columns to last key item
		key := ddb.Item{}
		for i, a := range idxAttribs {
			k := idxVals[i]
			v, _ := k.Value()
			key[a] = ddb.Value{k.Code, v}
		}

		return item, key, size, nil
	}

	return f, cols, nil
}

const scanItemCols = "item, LENGTH(item)"

// scanPrimaryKey is a rowScanFunc that reads a complete item and returns its
// primary key value. It's used for GetMany and Select without a projection.
// Caller must build query with scanItemCols.
func (s *Store) scanPrimaryKey(rows *sql.Rows) (ddb.Item, ddb.Item, int64, error) {
	item := ddb.Item{}
	var n int64
	err := rows.Scan(&item, &n)
	return item, s.ddb.PrimaryKey.AsKey(item), n, err
}

// scanIndexd is a rowScanFunc that reads a complete item and returns its
// secondary index values. It's used for Select with an index with an ALL
// projection.
func (s *Store) scanIndex(idx db.Index) rowScanFunc {
	return func(rows *sql.Rows) (ddb.Item, ddb.Item, int64, error) {
		item := ddb.Item{}
		var n int64
		err := rows.Scan(&item, &n)
		return item, idx.Idx.AsKey(item), n, err
	}
}
