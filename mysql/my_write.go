// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package mysql

// ~~
// ~~ Read comments in WriteTrx!
// ~~

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"runtime/debug"
	"sync/atomic"
	"time"

	"github.com/mlrd-tech/mlrd/db"
	"github.com/mlrd-tech/mlrd/ddb"
	merr "github.com/mlrd-tech/mlrd/errors"
	"github.com/mlrd-tech/mlrd/expr"
	"github.com/mlrd-tech/mlrd/metrics"
	"github.com/mlrd-tech/mlrd/mlog"
)

const (
	W_TRX byte = iota
	W_INSERT_UC
	W_INSERT_IF_NOT_EXISTS
	W_UPDATE_IF_EXISTS
	W_DELETE_UC
)

func ownTx(ctx context.Context) bool {
	_, ok := ctx.Value(db.TxContextKey{}).(*db.Tx)
	return !ok
}

func (s *Store) WriteTrx(ctx context.Context, input *ddb.WriteItem, op byte) (byte, *db.Tx, merr.Error) {
	tx, _ := ctx.Value(db.TxContextKey{}).(*db.Tx)

	cond := input.Condition != nil
	onlyRowExists := cond && input.Condition.RowExists && !input.Condition.Other
	onlyRowNotExists := cond && input.Condition.RowNotExists && !input.Condition.Other

	wType := W_TRX // use LockRow trx
	switch op {
	case ddb.W_PUT:
		if !cond {
			wType = W_INSERT_UC
		} else if onlyRowNotExists && tx == nil {
			// This fast path works only outside TxW (input.Tx = nil) because
			// TxW always materializes the row (LockRow), so "row not exists"
			// fails and/or optimistic insert returns dupe key. In TxW must
			// check item.d via checkWriteCondition.
			wType = W_INSERT_IF_NOT_EXISTS
		}
	case ddb.W_UPD:
		if onlyRowExists {
			wType = W_UPDATE_IF_EXISTS
		}
	case ddb.W_DEL:
		if !cond {
			wType = W_DELETE_UC
		}
	default:
		panic(fmt.Sprintf("invalid write code: %d", op))
	}

	// Always use TxW tx (input.Tx) if set; else allow fast path if no snapshot
	if tx != nil || (wType != W_TRX && !input.Snapshot()) {
		return wType, tx, nil
	}

	// Write needs a trx because one not given (input.Tx is nil because
	// it's a SQL-only mode), or it's not a fast path write (can't be safely
	// executed in a single statement), or a snapshot is needed. This latter
	// is why every write method must account for having a Tx and COMMIT at
	// end--write methods can return early _only_ on error.
	tx, err := s.LockRow(ctx, input.PK, true) // true = write
	if err != nil {
		werr := merr.ErrTrx{
			Err:       err,
			TableName: input.TableName,
			During:    "mysql.WriteTrx",
		}
		return wType, nil, werr
	}
	return wType, tx, nil // success: write trx open
}

func (s *Store) LockRow(ctx context.Context, pk [2]any, write bool) (*db.Tx, merr.Error) {
	if pk[0] == nil {
		panic("nil PK[0]")
	}
	var vals []driver.NamedValue
	if pk[1] != nil {
		vals = []driver.NamedValue{
			{Ordinal: 1, Value: pk[0]},
			{Ordinal: 2, Value: pk[1]},
		}
	} else {
		vals = []driver.NamedValue{
			{Ordinal: 1, Value: pk[0]},
		}
	}
	var ms string
	if write {
		ms = s.mewlWrite
	} else {
		ms = s.mewlRead
	}
	tx, err := db.BeginTx(ctx, s.db, ms, vals)
	if err != nil {
		return nil, merr.ErrTrx{
			Err:       err,
			TableName: s.tableName,
		}
	}
	return tx, nil
}

func (s *Store) writedone(werr merr.Error, tx *db.Tx, ownTx bool) merr.Error {
	//
	// DO NOT call this as `defer writedone()`. That evaluates the args
	// at the point of the defer call. This MUST be called like:
	//   defer func() { writedone() }()
	//

	// No write error (werr)? Then good, done. Or, there is a write error
	// but the Store doesn't own the trx (the API handler does), so let
	// the owner rollback.
	if werr == nil || tx == nil || !ownTx {
		return werr
	}

	// Error and store owns trx
	if err := tx.Rollback(); err != nil {
		return merr.ErrTrx{
			Err:       errors.Join(werr, err),
			Rollback:  true,
			During:    "mysql/writedone/trx.Rollback",
			TableName: s.tableName,
		}
	}

	return werr
}

func (s *Store) InsertOne(ctx context.Context, input *ddb.WriteItem) (out *ddb.WriteItemOutput, werr merr.Error) {
	//
	// USING IMPLICIT RETURN: out, werr
	//

	var t0 time.Time
	if input.Rec {
		t0 = time.Now()
		defer func() {
			s.tm.Record(metrics.TSQLInsert, time.Since(t0).Microseconds())
		}()
	}

	bytes, err := json.Marshal(input.Item)
	if err != nil {
		werr = merr.EncodeRow(err, input.TableName, "WriteItem", input.Item)
		return
	}
	vals := append(s.ddb.PrimaryKeyValues(input.Item), string(bytes))

	// -- Trx ---------------------------------------------------------------

	wType, tx, err := s.WriteTrx(ctx, input, ddb.W_PUT)
	if err != nil {
		werr = err.(merr.Error)
		return
	}
	ownTx := ownTx(ctx)
	defer func() {
		if err := recover(); err != nil {
			s.tm.Inc(metrics.Panic)
			mlog.Error(mlog.TABLE, s.tableName, "PANIC: %v: %s", err, debug.Stack())
			werr = merr.ErrQuery{Err: errors.Join(werr, fmt.Errorf("PANIC: %v", err))}
		}
		s.writedone(werr, tx, ownTx)
	}()

	// -- Execute -----------------------------------------------------------

	s.tm.Inc2(metrics.SQLWrite, metrics.SQLInsert)

	var before ddb.Item
	if input.SnapshotBefore() {
		before, _, werr = s.saveSnapshot(ctx, input, tx, &out)
		if werr != nil {
			return
		}
		if input.ReturnValuesCCF == ddb.ALL_OLD {
			defer func() { werr = s.ccf(werr, before, &out) }()
		}
	}

	switch wType {
	case W_INSERT_UC:
		s.tm.Inc(metrics.SQLInsertUC)
		if tx == nil {
			_, err = s.db.ExecContext(ctx, s.queryInsertOver, vals...)
		} else {
			_, err = tx.ExecContext(ctx, s.queryInsertOver, vals...)
		}
		if err != nil {
			werr = merr.ErrQuery{Err: err, Query: s.queryInsertOver}
			return
		}
	case W_INSERT_IF_NOT_EXISTS:
		if !ownTx {
			panic("mysql.InsertOne: W_INSERT_IF_NOT_EXISTS with TxW tx")
		}
		s.tm.Inc(metrics.SQLInsertNE)

		// Fast path optimistic INSERT: row does not exit -> success
		if tx == nil {
			_, err = s.db.ExecContext(ctx, s.queryInsert, vals...)
		} else {
			_, err = tx.ExecContext(ctx, s.queryInsert, vals...)
		}
		if err != nil {
			// Query error?
			if mysqlErrorCode(err) != duplicateKeyError {
				werr = merr.ErrQuery{Err: err, Query: s.queryInsertOver}
				return
			}

			// Row exists; need a trx to check state of item
			if tx == nil {
				ownTx = true
				tx, err = s.LockRow(ctx, input.PK, true)
				if err != nil {
					werr = merr.ErrTrx{
						Err:       err,
						TableName: input.TableName,
						During:    "mysql.WriteTrx",
					}
					return
				}
			}

			// Fast path optimistic insert failed (dupe key).
			// Does item exist or not (d=NULL or 1)? Possible results:
			//
			// Row/item      attribute_not_exist(pk) werr, itemExists
			// ------------- ----------------------- ----------------
			// d=1, {}		 TRUE					 nil,  false
			// d=NULL, {...} FALSE					 CCF,  true
			_, werr = s.checkWriteCondition(ctx, input, tx)
			if werr != nil {
				return
			}

			// Row exists but item does not (d=1) so condition passes
			_, err = tx.ExecContext(ctx, s.queryInsertOver, vals...)
			if err != nil {
				werr = merr.ErrQuery{Err: err, Query: s.queryInsertOver}
				return
			}

			// COMMIT below
		}
	default:
		// PutItem with condition that can't be optimized away. Overwrite item
		// if the condition passes.
		_, werr = s.checkWriteCondition(ctx, input, tx)
		if werr != nil {
			return
		}
		_, err = tx.ExecContext(ctx, s.queryInsertOver, vals...)
		if err != nil {
			werr = merr.ErrQuery{Err: err, Query: s.queryInsertOver}
			return
		}
	}

	if tx != nil && ownTx {
		if err := tx.Commit(); err != nil {
			werr = merr.ErrTrx{
				Err:       err,
				During:    "mysql/InsertOne",
				TableName: s.tableName,
			}
			return
		}
	}

	return // success
}

func (s *Store) UpdateOne(ctx context.Context, input *ddb.WriteItem) (out *ddb.WriteItemOutput, werr merr.Error) {
	//
	// USING IMPLICIT RETURN: out, werr
	//

	var t0 time.Time
	if input.Rec {
		t0 = time.Now()
		defer func() {
			s.tm.Record(metrics.TSQLUpdate, time.Since(t0).Microseconds())
		}()
	}

	// Can NOT change primary key (partition, sort) values:
	//   You cannot update the primary key attributes using UpdateItem.
	//   Instead, delete the item and use PutItem to create a new item with new attributes.
	// https://docs.aws.amazon.com/amazondynamodb/latest/developerguide/API_UpdateItem_v20111205.html

	// In DDB, update is either an update or an insert if the item doesn't
	// exist. INSERT...ODKU doesn't work because UpdateItem requires only a
	// primary key and update expression (i.e. no full item).
	//
	// This relies on https://github.com/go-sql-driver/mysql#clientfoundrows

	oldVals := input.ReturnValues == ddb.UPDATED_OLD
	newVals := input.ReturnValues == ddb.UPDATED_NEW

	u, err := SQLUpdate(input.Update, input, s.k2c, oldVals || newVals, s.storage.Number)
	if err != nil {
		if err == ErrNoUpdateExpr {
			// Update with no update expression is allowed. It becomes an
			// implicit insert without condition, so this method could call
			// InsertOne or special-case the upd SQL below, but this case is
			// such a bizarre outlier that a simple no-op update handles it
			// (plus checking proj != nil for snapshots). This makes for a
			// very pseudo-insert because it'll use the upsert path, which is
			// the slowest. The API logs this case, so users who rely on it
			// should really fix the app to PutItem instead.
			u = Update{SetSQL: "d=d"}
		} else {
			werr = merr.ErrExpr{
				Type: expr.UPDATE,
				Err:  err,
			}
			return
		}
	}

	var proj *ddb.Projection
	if (oldVals || newVals) && input.Update != nil {
		proj, _, err = ddb.NewProjection(&u.PathsWritten, nil, input)
		if err != nil {
			werr = merr.Internal(
				fmt.Errorf("UpdateOne: NewProjectionExpr: %w", err),
				mlog.TABLE,
				s.tableName,
			)
			return
		}
	}

	upd := "UPDATE " + s.tbl.Name + " SET " + u.SetSQL + " WHERE " + s.ddb.PrimaryKeyClause()
	if u.PathCheckSQL != "" {
		upd += " AND (" + u.PathCheckSQL + ")"
	}
	params := append(u.Params, s.ddb.PrimaryKeyValues(input.Key)...)

	// -- Trx ---------------------------------------------------------------

	wType, tx, werr := s.WriteTrx(ctx, input, ddb.W_UPD)
	if werr != nil {
		return
	}
	ownTx := ownTx(ctx)
	defer func() {
		if err := recover(); err != nil {
			s.tm.Inc(metrics.Panic)
			mlog.Error(mlog.TABLE, s.tableName, "PANIC: %v: %s", err, debug.Stack())
			werr = merr.ErrQuery{Err: errors.Join(werr, fmt.Errorf("PANIC: %v", err))}
		}
		s.writedone(werr, tx, ownTx)
	}()

	// -- Execute -----------------------------------------------------------

	s.tm.Inc2(metrics.SQLWrite, metrics.SQLUpdate)

	if input.SnapshotBefore() {
		var before ddb.Item
		before, _, werr = s.saveSnapshot(ctx, input, tx, &out)
		if werr != nil {
			return
		}
		if input.ReturnValuesCCF == ddb.ALL_OLD {
			defer func() { werr = s.ccf(werr, before, &out) }()
		}
		if oldVals { // UPDATED_OLD
			pb := ddb.Item{}
			if proj != nil {
				proj.Project(before, pb)
			}
			out.Attributes = pb
		}
	}

	switch wType {
	case W_UPDATE_IF_EXISTS:
		// Fast path: UPDATE and check if a row matched. If yes: success.
		// Else condition fails. This respects d: a ghost row (d=1) does
		// not exist, so for cond to pass the row must match d IS NULL.
		s.tm.Inc(metrics.SQLUpdateEX)
		var res sql.Result
		if tx == nil {
			res, err = s.db.ExecContext(ctx, upd, params...)
		} else {
			res, err = tx.ExecContext(ctx, upd, params...)
		}
		if err != nil {
			if mysqlErrorCode(err) == jsonPathNotExists {
				werr = merr.BadRequest(merr.B_INVALID, s.tableName, "one or more nested attribute does not exist")
			} else {
				werr = merr.ErrQuery{Err: err, Query: upd}
			}
			return
		}

		// n = matching rows because clientFoundRows=true
		// This is guaranteed correct because WHERE clause uses pk
		n, err := res.RowsAffected()
		if err != nil {
			werr = merr.ErrQuery{Err: err, Query: upd}
			return
		}
		if n != 1 { // no row matched (row does not exist)
			werr = merr.ErrConditionFails{
				Cond: input.Condition.Expr.Expr,
			}
			return
		}
	default:
		var itemExists bool
		itemExists, werr = s.checkWriteCondition(ctx, input, tx)
		if werr != nil {
			return
		}

		// Item does not exist (or is ghost row); upsert with pk attribs/vals
		if !itemExists {
			s.tm.Inc(metrics.SQLUpsert)

			bytes, err := json.Marshal(input.Key)
			if err != nil {
				werr = merr.EncodeRow(err, s.tableName, "upsert", input.Key)
				return
			}
			vals := append(s.ddb.PrimaryKeyValues(input.Key), string(bytes))

			// Insert row (create item with pk values). This shouldn't fail
			// because serializable trx is holding a gap lock _or_ a record
			// lock on a ghost row, which is why insert over (ODKU) is needed.
			_, err = tx.ExecContext(ctx, s.queryInsertOver, vals...)
			if err != nil {
				werr = merr.ErrQuery{Err: err, Query: s.queryInsertOver}
				return
			}
		}

		// Update newly inserted (upsert) row. SQLUpdate can translate
		// an update expr to SQL SET statements (and this can be thoroughly
		// tested for correctness), but it's not safe to translate an update
		// expr to SQL values that work in the INSERT above. This approach is
		// also correct because the trx holds a lock on the newly inserted
		// row (or the ghost row), which makes the subsequent update atomic.
		_, err = tx.ExecContext(ctx, upd, params...)
		if err != nil {
			if mysqlErrorCode(err) == jsonPathNotExists {
				werr = merr.BadRequest(merr.B_INVALID, s.tableName, "one or more nested attribute does not exist")
			} else {
				werr = merr.ErrQuery{Err: err, Query: upd}
			}
			return
		}
	}

	if newVals || input.ReturnValues == ddb.ALL_NEW {
		var after ddb.Item
		after, _, werr = s.saveSnapshot(ctx, input, tx, &out)
		if werr != nil {
			return
		}
		if newVals { // UPDATED_NEW
			pb := ddb.Item{}
			if proj != nil {
				proj.Project(after, pb)
			}
			out.Attributes = pb
		}
	}

	if tx != nil && ownTx {
		if err := tx.Commit(); err != nil {
			werr = merr.ErrTrx{
				Err:       err,
				During:    "mysql/UpdateOne",
				TableName: s.tableName,
			}
			return
		}
	}

	return // success
}

func (s *Store) DeleteOne(ctx context.Context, input *ddb.WriteItem) (out *ddb.WriteItemOutput, werr merr.Error) {
	//
	// USING IMPLICIT RETURN: out, werr
	//

	var t0 time.Time
	if input.Rec {
		t0 = time.Now()
		defer func() {
			s.tm.Record(metrics.TSQLDelete, time.Since(t0).Microseconds())
		}()
	}

	// -- Trx ---------------------------------------------------------------

	wType, tx, werr := s.WriteTrx(ctx, input, ddb.W_DEL)
	if werr != nil {
		return
	}
	ownTx := ownTx(ctx)
	defer func() {
		if err := recover(); err != nil {
			s.tm.Inc(metrics.Panic)
			mlog.Error(mlog.TABLE, s.tableName, "PANIC: %v: %s", err, debug.Stack())
			werr = merr.ErrQuery{Err: errors.Join(werr, fmt.Errorf("PANIC: %v", err))}
		}
		s.writedone(werr, tx, ownTx)
	}()

	// -- Execute -----------------------------------------------------------

	s.tm.Inc2(metrics.SQLWrite, metrics.SQLDelete)

	if input.SnapshotBefore() {
		var before ddb.Item
		before, _, werr = s.saveSnapshot(ctx, input, tx, &out)
		if werr != nil {
			return
		}
		if input.ReturnValuesCCF == ddb.ALL_OLD {
			defer func() { werr = s.ccf(werr, before, &out) }()
		}
	}

	var q string
	if input.SoftDelete {
		q = s.querySoftDelete
	} else {
		q = s.queryHardDelete
	}
	params := s.ddb.PrimaryKeyValues(input.Key)

	switch wType {
	case W_DELETE_UC:
		s.tm.Inc(metrics.SQLDeleteUC)
		var err error
		if tx == nil {
			_, err = s.db.ExecContext(ctx, q, params...)
		} else {
			_, err = tx.ExecContext(ctx, q, params...)
		}
		if err != nil {
			werr = merr.ErrQuery{Err: err, Query: q}
			return
		}
	default:
		_, werr = s.checkWriteCondition(ctx, input, tx)
		if werr != nil {
			return
		}
		_, err := tx.ExecContext(ctx, q, params...)
		if err != nil {
			werr = merr.ErrQuery{Err: err, Query: q}
			return
		}
	}

	if tx != nil && ownTx {
		if err := tx.Commit(); err != nil {
			werr = merr.ErrTrx{
				Err:       err,
				During:    "mysql/DeleteOne",
				TableName: s.tableName,
			}
			return
		}
	}

	return // success
}

func (s *Store) WriteMany(ctx context.Context, writes []ddb.BatchWrite, p db.Parallel) ([]ddb.BatchWrite, merr.Error) {
	// If not sharded, inserts and deletes could be written as bulk statements,
	// e.g. INSERT VALUES (...), (...), but currently they're not for
	// simplicity. This simple code works for both sharded and not sharded,
	// it's just not optimal for the latter.

	all := make([]string, len(writes))
	metric := make([]metrics.CounterType, len(writes))
	params := []any{}
	for i, w := range writes {
		if w.Delete != nil {
			if w.Delete.SoftDelete {
				all[i] = s.querySoftDelete
			} else {
				all[i] = s.queryHardDelete
			}
			metric[i] = metrics.SQLDelete
			params = append(params, s.ddb.PrimaryKeyValues(w.Delete.Key))
		} else { // Put
			all[i] = s.queryInsertOver
			metric[i] = metrics.SQLInsert
			bytes, err := json.Marshal(w.Put.Item)
			if err != nil {
				return nil, merr.EncodeRow(err, "", "WriteMany: Put", w.Put.Item)
			}
			p := s.ddb.PrimaryKeyValues(w.Put.Item)
			p = append(p, string(bytes))
			params = append(params, p)
		}
	}

	var redo db.Slice[ddb.BatchWrite] // thread-safe []ddb.BatchWrite
	timeout := &atomic.Bool{}
	for i := range all {
		p.Next()
		if timeout.Load() {
			redo.Append(writes[i:]...)
			p.Done()
			break
		}
		go func() {
			defer func() {
				if err := recover(); err != nil {
					s.tm.Inc(metrics.Panic)
					mlog.Error(mlog.SQL, s.tableName, "PANIC: mysql.Store.WriteMany: %v: %s", err, debug.Stack())
					redo.Append(writes[i])
				}
				p.Done()
			}()

			s.tm.Inc2(metrics.SQLWrite, metric[i]) // Delete || Insert
			_, err := s.db.ExecContext(ctx, all[i], params[i].([]any)...)
			if err != nil {
				timeout.Store(ctx.Err() != nil)
				redo.Append(writes[i])
				msg := fmt.Sprintf("batch write %d of %d failed: %v", i+1, len(all), err)
				mlog.Warn(mlog.SQL, s.tableName, "%s", msg)
			}
		}()
	}
	p.Wait()
	return redo.Slice(), nil
}

func (s *Store) checkWriteCondition(ctx context.Context, input *ddb.WriteItem, tx *db.Tx) (itemExists bool, werr merr.Error) {
	//
	// USING IMPLICIT RETURN: itemExists, werr
	//

	if tx == nil {
		panic("mysql.checkWriteCondition: tx nil")
	}

	s.tm.Inc(metrics.SQLCheckCond)

	var q string
	var params []any
	if input.Condition != nil {
		condSQL, condParams, err := SQLCondition(input.Condition.Expr, input, s.k2c, s.storage.Number)
		if err != nil {
			werr = merr.ErrExpr{
				Type: expr.COND,
				Expr: input.Condition.Expr.Expr,
				Err:  err,
			}
			return
		}
		// ~~ CRITICAL: condSQL must be wrapped in () for correct logical
		// binding/precedence, i.e. don't bind to anything before it
		q = s.itemExists + " AND (" + condSQL + ")"
		params = make([]any, 0, s.ddb.KeyParts()+len(condParams))
		params = append(params, s.ddb.PrimaryKeyValues(input.PkItem())...)
		params = append(params, condParams...)
	} else {
		q = s.itemExists
		params = s.ddb.PrimaryKeyValues(input.PkItem())
	}

	// -- Execute --
	var d byte
	if err := tx.QueryRowContext(ctx, q, params...).Scan(&d); err != nil {
		if err == sql.ErrNoRows { // fail (ccf)
			itemExists = false // now row = no item, but see itemExists below
			if input.Condition != nil {
				werr = merr.ErrConditionFails{
					Cond: input.Condition.Expr.Expr,
				}
			}
		} else {
			werr = merr.ErrQuery{Err: err, Query: q}
		}
		return
	}

	// There's always a row because of row materialization, but the item exists
	// only if it's not empty and not soft deleted. So whereas no row = no item,
	// it's possible row but no item.
	itemExists = d == 0
	if !itemExists {
		s.tm.Inc(metrics.SQLItemNE)
	}

	return // condition passes
}
