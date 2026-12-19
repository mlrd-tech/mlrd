// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

// Package mysql provides mlrd on MySQL by implementing store interfaces.
package mysql

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/go-sql-driver/mysql"
	"github.com/shopspring/decimal"

	"github.com/mlrd-tech/mlrd/db"
	"github.com/mlrd-tech/mlrd/ddb"
	merr "github.com/mlrd-tech/mlrd/errors"
	"github.com/mlrd-tech/mlrd/ff"
	"github.com/mlrd-tech/mlrd/limit"
	"github.com/mlrd-tech/mlrd/metrics"
	"github.com/mlrd-tech/mlrd/mlog"
	"github.com/mlrd-tech/mlrd/util"
)

func init() {
	var _ mysql.Logger = mlog.MySQLDriver
	mysql.SetLogger(mlog.MySQLDriver)
}

var DefaultNumberFormat = "DECIMAL(65,30)" // max

type options struct {
	PkLen  uint   `yaml:"pk_len"`
	SkLen  uint   `yaml:"sk_len"`
	VGC    bool   `yaml:"vgc"`
	Number string `yaml:"number"`
}

func defaultOptions() options {
	return options{
		PkLen:  2048,
		SkLen:  1024,
		VGC:    false,
		Number: DefaultNumberFormat,
	}
}

const PRIMARY_KEY = ""

type Store struct {
	tableName string
	tbl       db.Table
	tm        *metrics.Recorder
	// --
	db      *sql.DB
	ddb     *ddb.Table
	my      *db.Config
	storage options
	limit   limit.Set
	// --
	idx             map[string]db.Index // DDB index name => SQL idx/col
	k2c             db.Amap             // attribute key => SQL column
	fromWhere       string
	queryGetOne     string
	queryInsert     string // insert
	queryInsertOver string // insert ODKU item=new.item, d=null
	queryHardDelete string // delete
	querySoftDelete string // update set d=1, item={}
	queryBefore     string
	mewlWrite       string
	mewlRead        string
	itemExists      string
	// --
	dataSize   int64
	idxSize    int64
	rowCount   int64
	avgRowSize int64
	scanLimit  int64
}

var _ db.DataStore = &Store{}

func NewStore(cfg *db.Config, ddb *ddb.Table, lm limit.Set, tm *metrics.Recorder) *Store {
	return &Store{
		tableName: ddb.TableName,
		tbl:       db.NewTable(*ddb, cfg.Node),
		tm:        tm,
		ddb:       ddb,
		my:        cfg,
		storage:   defaultOptions(),
		limit:     lm,
		idx:       map[string]db.Index{},
		k2c:       db.Amap{},
	}
}

func (s *Store) Init(ctx context.Context, ddl db.DDL) error {
	mlog.Debug(mlog.INIT, s.tableName, "db.MySQL.Init")

	// -- Connect -----------------------------------------------------------
	var err error
	s.db, err = db.Connect(s.my.Node, s.tableName)
	if err != nil {
		return err
	}

	var iso string
	if err := s.db.QueryRow("SELECT @@transaction_isolation").Scan(&iso); err != nil {
		return fmt.Errorf("SELECT @@transaction_isolation: %w", err)
	}
	if iso != "READ-COMMITTED" {
		return fmt.Errorf("transaction_isolation level %s, need READ-COMMITTED", iso)
	}

	// -- Prepare indexes ---------------------------------------------------

	// Map DDB indexes to SQL columns and indexes that have prefixed names and
	// are escaped and quoted. The latter prevents SQL injection. The prefix
	// ensures user-defined index names and attribute don't collide with built-
	// in columns.
	s.idx = mapIndexes(s.ddb, s.k2c)

	// Pre-prepare all index projections. This done here (by SQL store) becuase
	// it needs a db.Indexer to resolve keyAttrib -> sqlColumn, which is k2c.
	// This is done once to write the projection's internal SQL col list--it's
	// 1st retval--and doing it here avoids race conditions.
	for name, idx := range s.ddb.Indexes {
		_, _, err := idx.Projection.Prepare(ddb.Item{}, s.k2c)
		if err != nil {
			return fmt.Errorf("index %s: Projection.Prepare: %s", name, err)
		}
	}

	// -- Check and create data table ---------------------------------------

	if err := util.ToStruct(s.my.Options, &s.storage); err != nil {
		return fmt.Errorf("invalid sql node options: %s", err)
	}

	if !ddb.ValidTableName(s.my.TableName) {
		return fmt.Errorf("invalid table name")
	}

	if s.my.Flags.Enabled(ff.SQL_CHECK_TABLE) {
		if err := s.CheckTable(ctx, ddl); err != nil {
			return fmt.Errorf("checkTable: %s", err)
		}
	} else {
		mlog.Warn(mlog.TABLE, s.tableName, "sql-check-table disabled")
	}

	if err = s.tableSize(ctx); err != nil {
		return err
	}

	// -- Write reusable SQL fragments --------------------------------------

	pkCols, pkParams := s.ddb.PrimaryKeyColumns()

	s.fromWhere = fmt.Sprintf("FROM %s WHERE %s", s.tbl, s.ddb.PrimaryKeyClause())

	s.queryGetOne = fmt.Sprintf("SELECT item FROM %s WHERE %s", s.tbl, s.ddb.PrimaryKeyClause())

	s.queryHardDelete = fmt.Sprintf("DELETE FROM %s WHERE %s", s.tbl, s.ddb.PrimaryKeyClauseAny())
	s.querySoftDelete = fmt.Sprintf("UPDATE %s SET d=1, item='{}' WHERE %s", s.tbl, s.ddb.PrimaryKeyClauseAny())

	s.queryInsert = fmt.Sprintf("INSERT INTO %s (%s, item) VALUES (%s, ?)", s.tbl, pkCols, pkParams)

	s.queryInsertOver = s.queryInsert + " AS new ON DUPLICATE KEY UPDATE item=new.item, d=NULL"

	// MEWL must create empty item {} with d=1 so checkWriteCondition works
	// because d=1 = itemExists=false and that tells update to upsert first
	// (i.e. create item with pk values). Soft delete also sets d=1, item={}
	// for same reason.
	//
	// Empty item is {} not NULL because it's a lot easier to reason about and
	// get right. E.g. attribute_exists->JSON_CONTAINS_PATH(item, 'one', '$.A')
	// returns true/false with item={} so it works in a WHERE clause, but it
	// returns NULL with item=NULL so to make that work in WHERE it'd need
	// IFNULL(..., TRUE). Fine until attribute_NOT_exists: "IFNULL(NOT ...,
	// TRUE)" not "NOT IFNULL(..., TRUE)". Little nuances like that make
	// dealing with {} a lot more clear.
	mewl := fmt.Sprintf("BEGIN; INSERT INTO %s (%s, item, d) VALUES (%s, '{}', 1) ON DUPLICATE KEY UPDATE ", s.tbl, pkCols, pkParams)
	s.mewlRead = mewl + `d=d`
	s.mewlWrite = mewl + `v=v+1`

	s.itemExists = fmt.Sprintf("SELECT IFNULL(d, 0) FROM %s WHERE %s", s.tbl, s.ddb.PrimaryKeyClauseAny())
	s.queryBefore = fmt.Sprintf("SELECT /* old */ item, IFNULL(d, 0) FROM %s WHERE %s FOR UPDATE", s.tbl, s.ddb.PrimaryKeyClauseAny())

	return nil
}

func scanners(vs []ddb.ValueScanner) []any {
	a := make([]any, len(vs))
	for i := range vs {
		a[i] = &vs[i]
	}
	return a
}

const (
	duplicateKeyError uint16 = 1062
	jsonPathNotExists uint16 = 3966
)

var (
	ErrTableDoesNotExist = errors.New("table does not exist")
	ErrTableIsEmpty      = errors.New("table is empty")
)

func mysqlErrorCode(err error) uint16 {
	if val, ok := err.(*mysql.MySQLError); ok {
		return val.Number
	}
	return 0 // not a mysql error
}

func (s *Store) saveSnapshot(ctx context.Context, input *ddb.WriteItem, tx *db.Tx, out **ddb.WriteItemOutput) (snapshot ddb.Item, deleted bool, werr merr.Error) {
	if tx == nil {
		panic("saveSnapshot tx nil")
	}

	s.tm.Inc(metrics.SQLReadSnapshot)

	var j json.RawMessage
	var d byte
	err := tx.QueryRowContext(ctx, s.queryBefore, s.ddb.PrimaryKeyValues(input.PkItem())...).Scan(&j, &d)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, d == 1, nil
		}
		werr = merr.ErrQuery{Err: err, Query: s.queryBefore}
		return
	}
	if err := json.Unmarshal(j, &snapshot); err != nil {
		werr = merr.DecodeRow(err, input.TableName, "snapshotBefore", snapshot)
		return
	}

	if *out == nil {
		*out = &ddb.WriteItemOutput{}
	}
	(*out).Attributes = snapshot

	return snapshot, d == 1, nil
}

func (s *Store) ccf(werr merr.Error, snapshot ddb.Item, out **ddb.WriteItemOutput) merr.Error {
	if werr == nil {
		return nil
	}

	// If write fails, clear out (so write method returns nil, err) and return
	// snapshot via ErrConditionFails.Input, which API.replyError will include.
	// Excpetion: in TxW, don't clobber the Tx: it belongs to the API.
	if *out != nil {
		*out = nil
	}
	condFail, ok := werr.(merr.ErrConditionFails)
	if !ok {
		return werr
	}
	condFail.Item = snapshot
	return condFail
}

const tblSize = `SELECT DATA_LENGTH, INDEX_LENGTH, TABLE_ROWS, AVG_ROW_LENGTH FROM INFORMATION_SCHEMA.TABLES WHERE TABLE_SCHEMA=? AND TABLE_NAME=?`

func (s *Store) tableSize(ctx context.Context) error {
	err := s.db.QueryRowContext(ctx, tblSize, s.my.Db, s.my.TableName).Scan(&s.dataSize, &s.idxSize, &s.rowCount, &s.avgRowSize)
	if err != nil {
		return err
	}

	// Round up to next 100th value, e.g. 2219 -> 2300, because we tend to
	// underestimate the item size because JSONB has overhead but it becomes
	// smaller once json.Marshal removes all whitespace. Also, this helps
	// ensure different instances don't use different limits. If the avg row
	// size change a little, we don't want one instance doing LIMIT 2219 and
	// another doing LIMIT 2203 and another LIMIT 2210. Rounding up should
	// make all instances use LIMIT 2300.
	if s.avgRowSize < 10 {
		s.avgRowSize = 1000
	}
	n := s.limit.Get(limit.ScanSize) / s.avgRowSize
	for n%100 != 0 {
		n++
	}
	s.scanLimit = n

	mlog.Info(mlog.INIT, s.tableName, "data size: %d index size: %d row count: %d avg row size: %d scan limit: %d", s.dataSize, s.idxSize, s.rowCount, s.avgRowSize, s.scanLimit)
	return nil
}

// Value returns v as a real MySQL value (r) and its SQL query placeholder (p).
// p is always returned. If r is non-nil, then p is the SQL placeholder to use
// for r. If r is nil, then p is a SQL literal that's safe to include directly
// in the query string, like {B,true} -> TRUE.
func Value(v ddb.Value, numberType string) (string, any, error) {
	switch v.Code {
	case ddb.N:
		dec, err := decimal.NewFromString(v.Data.(string))
		if err != nil {
			return "", nil, fmt.Errorf("%v not a number: %s", v.Data, err)
		}
		return "CAST(? AS " + numberType + ")", dec, nil
	case ddb.B:
		// B is base64 on the wire (when stored and transmitted as JSON) but
		// compared as binary (byte sequence)
		switch v := v.Data.(type) {
		case string:
			b, err := base64.StdEncoding.DecodeString(v)
			return "?", b, err
		case []byte:
			return "?", v, nil
		default:
			return "", nil, fmt.Errorf("B value is %T, not string or []byte", v)
		}
	case ddb.BOOL:
		if v.Data.(bool) {
			return "TRUE", nil, nil
		}
		return "FALSE", nil, nil
	case ddb.NULL:
		// DDB allows only {"NULL": true}; {"NULL": false} is invalid
		return "TRUE", nil, nil
	default:
		return "?", v.Data, nil
	}
}

func mapIndexes(tc *ddb.Table, k2c db.Amap) map[string]db.Index {
	idx := map[string]db.Index{}
	pri := db.NewIndex(PRIMARY_KEY, tc.PrimaryKey, nil, "", k2c)
	pri.Idx.Internal = true
	idx[PRIMARY_KEY] = pri
	prefix := map[bool]string{
		true:  "",
		false: idxPrefix,
	}
	for name, d := range tc.Indexes {
		idx[name] = db.NewIndex(name, d, &pri, prefix[d.Internal], k2c)
	}
	return idx
}

func createTable(ctx context.Context, db *sql.DB, def string, tbl db.Table, ddl db.DDL) error {
	exists, err := tbl.Exists(db)
	if err != nil {
		return err
	}
	if !exists {
		if ddl == nil {
			return fmt.Errorf("table does not exist: %s", tbl.Name)
		}
		return ddl.Exec(ctx, tbl, def)
	}
	return nil // table exists
}
