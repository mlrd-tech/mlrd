// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package mysql

import (
	"context"
	"database/sql"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/mlrd-tech/mlrd/db"
	"github.com/mlrd-tech/mlrd/ddb"
	"github.com/mlrd-tech/mlrd/ff"
	"github.com/mlrd-tech/mlrd/mlog"
	"github.com/mlrd-tech/mlrd/util"
)

type TableAdmin struct{ db *sql.DB }

var _ db.TableAdmin = &TableAdmin{}

func NewTableAdmin(node db.Node) (*TableAdmin, error) {
	var err error
	a := &TableAdmin{}
	a.db, err = db.Connect(node, "")
	if err != nil {
		return nil, err
	}
	a.db.SetMaxOpenConns(2)
	a.db.SetMaxIdleConns(2)
	a.db.SetConnMaxIdleTime(20 * time.Second)
	return a, nil
}

func (m *TableAdmin) CreateTable(ctx context.Context, ddb *ddb.Table, sql *db.Node) error {
	mlog.Info(mlog.TABLE, ddb.TableName, "creating table")
	return createTable(ctx, ddb, *sql, defaultOptions(), m.db)
}

func (m *TableAdmin) DropTable(ctx context.Context, tbl db.Table) error {
	conn, err := use(ctx, m.db, tbl.Database())
	if err != nil {
		return err
	}
	defer conn.Close()
	q := "DROP TABLE IF EXISTS " + tbl.Name
	mlog.Warn(mlog.SQL, tbl.DDB, "%s", q)
	_, err = conn.ExecContext(ctx, q)
	return err
}

// --------------------------------------------------------------------------

type Ctrl struct {
	tbl db.Table
	my  *db.Config
	tc  *ddb.Table
	// --
	tableName string
	db        *sql.DB
	storage   options
}

var _ db.Controller = &Ctrl{}

func NewCtrl(tbl db.Table, cfg *db.Config, tc *ddb.Table) *Ctrl {
	c := &Ctrl{
		tbl:       tbl,
		my:        cfg,
		tc:        tc,
		tableName: tbl.DDB,
		storage:   defaultOptions(),
	}
	return c
}

func (c *Ctrl) Init(ctx context.Context) error {
	if !ddb.ValidTableName(c.my.TableName) {
		return fmt.Errorf("invalid table name")
	}

	var err error
	c.db, err = db.ConnectAux(c.my.Node, c.tbl.DDB)
	if err != nil {
		return err
	}
	c.db.SetMaxOpenConns(2)
	c.db.SetMaxIdleConns(2) // no idle conns; re-auth every time
	c.db.SetConnMaxIdleTime(4 * time.Second)

	if c.my.Flags.Disabled(ff.SQL_CHECK_TABLE) {
		mlog.Warn(mlog.INIT, c.tableName, "check table disabled")
		return nil
	}

	if err := util.ToStruct(c.my.Options, &c.storage); err != nil {
		return fmt.Errorf("invalid sql node options: %s", err)
	}

	tbl := db.NewTable(*c.tc, c.my.Node)
	exists, err := tableExists(c.db, tbl)
	if err != nil {
		return err
	}
	if !exists {
		if c.my.Flags.Disabled(ff.SQL_CREATE_TABLE) {
			return fmt.Errorf("table does not exits and create table is disabled")
		}
		err = createTable(ctx, c.tc, c.my.Node, c.storage, c.db)
		if err != nil {
			return err
		}
	}

	return c.CheckTable(ctx)
}

func (c *Ctrl) CheckTable(ctx context.Context) error {
	mlog.Debug(mlog.INIT, c.tableName, "store.MySQL.CheckDataTable")

	cols, err := tableCols(ctx, c.db, c.my.Db, c.my.TableName)
	if err != nil {
		return err
	}

	exists := len(cols) > 0

	hasSK := c.tc.PrimaryKey.SortKey != ""
	haspk := false
	hassk := false // if needed
	hasitem := false
	for _, col := range cols {
		switch col.name {
		case "pk", "sk":
			var code ddb.Code
			var size int
			if col.name == "pk" {
				haspk = true
				code = c.tc.PrimaryKey.PkCode
				size = int(c.storage.PkLen)
			} else {
				hassk = true
				code = c.tc.PrimaryKey.SkCode
				size = int(c.storage.SkLen)
			}

			colType := fmt.Sprintf("varbinary(%d)", size)
			if code == ddb.N {
				colType = strings.ReplaceAll(strings.ToLower(c.storage.Number), " ", "")
			}

			// Both pk and sk must be varbinary or Number type and NOT NULL
			if strings.ToLower(col.dataType) != colType {
				return fmt.Errorf("invalid %s column: data type %s, must be %s", col.name, strings.ToLower(col.dataType), colType)
			}
			if strings.ToLower(col.nullable) != "no" {
				return fmt.Errorf("invalid %s column: is nullable, must be NOT NULL", col.name)
			}

			// pk must be 2048 bytes, sk 1024, or as configured
			if code != ddb.N && col.octetLen != size {
				return fmt.Errorf("invalid %s column: octet length %d, must be %d", col.name, col.octetLen, c.storage.PkLen)
			}

			// Must be part of primary key
			if strings.ToLower(col.key) != "pri" {
				return fmt.Errorf("invalid %s column: must be primary col.key", col.name)
			}

			if col.name == "sk" && !hasSK {
				return fmt.Errorf("table %s.%s must not have sk column beuse DynamoDB primary col.key does not have a sort col.key", c.my.Db, c.my.TableName)
			}
		case "item":
			hasitem = true
			if strings.ToLower(col.dataType) != `json` {
				return fmt.Errorf("item column wrong type: %s, must be json", col.dataType)
			}
			if strings.ToLower(col.nullable) != "no" {
				return fmt.Errorf("invalid %s column: is nullable, must be NOT NULL", col.name)
			}
			// default:
			//	cols[col.name] = col
		}
	}

	if !exists {
		return ErrTableDoesNotExist // might be auto-created
	}
	if !haspk {
		return fmt.Errorf("missing pk column")
	}
	if hasSK && !hassk {
		return fmt.Errorf("missing sk column")
	}
	if !hasitem {
		return fmt.Errorf("missing item column")
	}

	// -- Indexes -----------------------------------------------------------

	missing, err := c.CheckIndexes(ctx)
	if err != nil {
		return err
	}
	if len(missing) > 0 {
		mlog.Debug(mlog.INIT, c.tableName, "missing idx: %+v", missing)
		if c.my.Flags.Disabled(ff.SQL_CREATE_INDEXES) {
			names := strings.Join(slices.Collect(maps.Keys(missing)), ", ")
			n := "indexes"
			if len(missing) == 1 {
				n = "index"
			}
			return fmt.Errorf("missing %d SQL %s on table %s: %s; create the missing indexes, or remove them from the table config file", len(missing), n, c.tableName, names)
		}
		if err := c.createIndexes(ctx, cols, missing); err != nil {
			return err
		}
	}

	return nil
}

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

const (
	dataTableDef = `CREATE TABLE IF NOT EXISTS %s (
  %s
  item json             NOT NULL,
  d    tinyint unsigned NULL     DEFAULT NULL,
  v    bigint  unsigned NOT NULL DEFAULT 1,
  PRIMARY KEY (%s),
  INDEX (d)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin`
	addColumn = `ADD COLUMN %s %s GENERATED ALWAYS AS (%s) %s`
	addIndex  = `ADD INDEX %s (%s)`
	descTable = `SELECT COLUMN_NAME, COLUMN_TYPE, COALESCE(CHARACTER_OCTET_LENGTH, 0) LEN, IS_NULLABLE, COLUMN_KEY, COALESCE(GENERATION_EXPRESSION, '') EXPR FROM INFORMATION_SCHEMA.COLUMNS WHERE TABLE_SCHEMA=? AND TABLE_NAME=?`
)

type colDef struct {
	name     string
	dataType string
	octetLen int
	nullable string
	key      string
	expr     string
}

func tableCols(ctx context.Context, db *sql.DB, dbName, tableName string) (map[string]colDef, error) {
	cols := map[string]colDef{}
	rows, err := db.QueryContext(ctx, descTable, dbName, tableName)
	if err != nil {
		return cols, err
	}
	defer rows.Close()
	for rows.Next() {
		var col colDef
		if err := rows.Scan(&col.name, &col.dataType, &col.octetLen, &col.nullable, &col.key, &col.expr); err != nil {
			return cols, err
		}
		cols[col.name] = col
	}
	return cols, nil
}

func (c *Ctrl) AddIndex(ctx context.Context) error {
	return nil
}

func (c *Ctrl) RemoveIndex(ctx context.Context) error {
	return nil
}

var idxPrefix = `_`

func (c *Ctrl) createIndexes(ctx context.Context, cols map[string]colDef, missingIdx map[string]db.Index) error {
	conn, err := use(ctx, c.db, c.tbl.Database())
	if err != nil {
		return err
	}
	defer conn.Close()

	// ----------------------------------------------------------------------
	// 1. Create missing generated columns

	// Check all indexes for missing columns. Indexes can, of course, share
	// columns, e.g. idx1<foo> and idx2<foo, bar>, so column only needs to
	// be created once for all indexes that use it.
	type missingCol struct {
		col   string   // "_A"
		jp    string   // $.A.S
		code  ddb.Code // S, N, B
		after string   // _B
	}
	missingIdxCols := map[string]missingCol{}
	for _, idx := range missingIdx {
		litPk := litCol(idx, true) // underlying, unquoted literal column
		if _, ok := cols[litPk]; !ok {
			missingIdxCols[litPk] = missingCol{
				col:  idx.PkCol,
				jp:   "$." + ddb.EscapePath(idx.Idx.PkName) + "." + idx.PkCode.String(),
				code: idx.PkCode,
			}
		}
		if idx.SkCol != "" {
			litSk := litCol(idx, false)
			if _, ok := cols[litSk]; !ok {
				missingIdxCols[litSk] = missingCol{
					col:  idx.SkCol,
					jp:   "$." + ddb.EscapePath(idx.Idx.SkName) + "." + idx.SkCode.String(),
					code: idx.SkCode,
				}
			}
		}
		/*
			for _, k := range idx.Include { // projection attributes
				ktype, kname, _ := ddb.ParseKey(k) // already validated
				if _, ok := colNames[kname]; !ok {
					colNames[kname] = nil
				}
			}
		*/
	}

	if len(missingIdxCols) > 0 {
		// Inject "v" so secondary index cols inserted after internal cols.
		prevCol := "v"
		sortedColNames := slices.Sorted(maps.Keys(missingIdxCols))
		for _, name := range sortedColNames {
			if _, ok := cols[name]; ok {
				continue // col exists
			}
			m := missingIdxCols[name]
			m.after = prevCol
			prevCol = m.col
			missingIdxCols[name] = m
		}

		varbinary := fmt.Sprintf("VARBINARY(%d)", c.storage.PkLen)
		storedOrVirtual := "STORED" // default
		if c.storage.VGC {
			storedOrVirtual = "VIRTUAL"
		}

		stmt := make([]string, 0, len(sortedColNames))
		for _, name := range sortedColNames {
			// DO NOT use name in SQL! It's a column literal name!
			// Use ONLY idx.col, which is safe idx.PkCol or idx.SkCol!
			idx := missingIdxCols[name]
			var colType string
			var colDef string
			switch idx.code {
			// JSON_VALUE needs RETURNING CHAR (no length) for strings, else
			// it returns VARCHAR(512) and longer values are NULL.
			case ddb.S:
				colType = varbinary
				colDef = `JSON_VALUE(item, '` + idx.jp + `' RETURNING CHAR)`
			case ddb.N:
				colType = c.storage.Number
				colDef = `JSON_VALUE(item, '` + idx.jp + `' RETURNING ` + colType + `)`
			case ddb.B:
				colType = varbinary
				colDef = `FROM_BASE64(JSON_VALUE(item, '` + idx.jp + `' RETURNING CHAR))`
			}
			s := fmt.Sprintf(addColumn, idx.col, colType, colDef, storedOrVirtual)
			if idx.after != "" {
				s += " AFTER " + idx.after
			}
			stmt = append(stmt, s)
		}

		q := "ALTER TABLE " + c.tbl.Name + " " + strings.Join(stmt, ", ")
		mlog.Info(mlog.INIT, c.tableName, "%s", q)
		if _, err := conn.ExecContext(ctx, q); err != nil {
			return err
		}
	}

	// ----------------------------------------------------------------------
	// 2. Create secondary indexes on the generated columns

	stmt := make([]string, len(missingIdx))
	i := 0
	for _, idx := range missingIdx {
		var a string
		if idx.PkCode != ddb.N {
			a = fmt.Sprintf("%s(%d)", idx.PkCol, c.storage.PkLen)
		} else {
			a = fmt.Sprintf("%s", idx.PkCol)
		}
		if idx.SkCol != "" {
			if idx.SkCode != ddb.N {
				a += fmt.Sprintf(", %s(%d)", idx.SkCol, c.storage.SkLen)
			} else {
				a += fmt.Sprintf(", %s", idx.SkCol)
			}
		}
		//for _, k := range idx.Included {
		//	a += fmt.Sprintf(", %s", db.Ident(idxPrefix+k.Col))
		//}
		stmt[i] = fmt.Sprintf(addIndex, idx.Name, a)
		i += 1
	}
	q := "ALTER TABLE " + c.tbl.Name + " " + strings.Join(stmt, ", ")
	mlog.Info(mlog.INIT, c.tableName, "%s", q)
	if _, err := conn.ExecContext(ctx, q); err != nil {
		return err
	}

	return nil
}

const idxQuery = `SELECT index_name, COALESCE(column_name, '') AS col_name, seq_in_index, nullable, index_type, is_visible FROM information_schema.statistics WHERE table_schema=? AND table_name=? ORDER BY index_name, seq_in_index`

type idx struct {
	name     string
	col      string
	seq      int
	nullable string
	idxtype  string
	visible  string
}

func (c *Ctrl) CheckIndexes(ctx context.Context) (map[string]db.Index, error) {
	mlog.Debug(mlog.INIT, c.tableName, "store.MySQL.CheckIndexes")
	rows, err := c.db.QueryContext(ctx, idxQuery, c.my.Db, c.my.TableName)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	missing := mapIndexes(c.tc, nil)
	for _, k := range slices.Collect(maps.Keys(missing)) {
		if missing[k].Idx.Internal {
			continue
		}
		missing[idxPrefix+k] = missing[k]
		delete(missing, k)
	}
	havePrimaryKey := false

	def := [2]idx{} // DDB indexes are always 1 or 2 cols: <pk> or <pk, sk>
	for rows.Next() {
		var i idx
		err := rows.Scan(&i.name, &i.col, &i.seq, &i.nullable, &i.idxtype, &i.visible)
		if err != nil {
			return nil, err
		}
		switch i.seq {
		case 1:
			// If seq not zero, it's a previous single-col index
			if def[0].seq == 1 {
				if err := c.checkIdx(def, missing); err != nil {
					return nil, err
				}
				delete(missing, def[0].name)
			}
			havePrimaryKey = !havePrimaryKey && def[0].name == `PRIMARY`

			// New index col1, might have col2 (next row)
			def[0] = i     // pk
			def[1] = idx{} // sk? if next row seq=2
		case 2:
			// Complete index: pk, sk
			def[1] = i // sk
			if err := c.checkIdx(def, missing); err != nil {
				return nil, err
			}
			delete(missing, def[0].name)

			// Reset idx def to zero values
			def[0] = idx{} // pk
			def[1] = idx{} // sk
		default:
			return nil, fmt.Errorf("invalid index: %s: seq > 2: %d", i.name, i.seq)
		}
	}

	// Process last idx, if any
	if def[0].seq == 1 {
		if err := c.checkIdx(def, missing); err != nil {
			return nil, err
		}
	}
	delete(missing, def[0].name)
	havePrimaryKey = !havePrimaryKey && def[0].name == `PRIMARY`

	if havePrimaryKey {
		delete(missing, PRIMARY_KEY)
	}

	return missing, nil
}

func (c *Ctrl) checkIdx(def [2]idx, all map[string]db.Index) error {
	mlog.Debug(mlog.INIT, c.tableName, "idx: %+v", def)
	// MySQL doesn't allow duplicate index names; don't have to check that

	// CheckDataTable verifies that pk columns exist; here, we verify that
	// they're in the right order: <pk, sk> (of course), not <sk, pk>
	switch def[0].name {
	case `PRIMARY`:
		if c.tc.PrimaryKey.SortKey != "" { // have sk
			if def[1].seq == 0 { // nonexistent
				return fmt.Errorf("primary key does not cover columns <pk, sk>, only <%s>", def[0].col)
			}
			if def[0].col != `pk` {
				return fmt.Errorf("primary key first column not pk: %s; key definition must be <pk, sk>", def[0].col)
			}
			if def[1].col != `sk` {
				return fmt.Errorf("primary key second column not sk: %s; key definition must be <pk, sk>", def[1].col)
			}
		} else {
			if def[1].seq != 0 { // exists but shouldn't
				return fmt.Errorf("primary key covers two columns, should only cover <pk> beuse not sort key is defined")
			}
			if def[0].col != `pk` {
				return fmt.Errorf("primary key column not pk: %s; key definition must be <pk>", def[0].col)
			}
		}
		return nil // primary key OK
	case `d`: // soft delete column index
		if def[0].col != `d` {
			return fmt.Errorf("d index not defined on d column: %s", def[0].col)
		}
		if strings.ToUpper(def[0].nullable) != `YES` {
			return fmt.Errorf("d index not nullable")
		}
		if def[1].col != "" {
			return fmt.Errorf("d index covers more than d column: %s", def[1].col)
		}
		return nil
	}

	/*
		            | Invisible      | Visible
		------------+----------------+----------------
		Defined     | Warn[1], ignore| _Usable_
		Not Defined | debug, ignore  | Warn[2], ignore
	*/

	// Check secondary index
	invisible := strings.ToUpper(def[0].visible) == "NO"
	idx, defined := all[def[0].name]
	if !defined {
		if invisible { // not defined, invisible
			mlog.Debug(mlog.INIT, c.tableName, "invisible idx: %+v", def)
		} else { // not defined, visible
			msg := fmt.Sprintf("SQL index %s is visible but not defined in ddb.indexes; index not usable until defined", def[0].name)
			if c.my.Flags.Enabled(ff.SQL_INDEX_VISIBLE_WARN) {
				mlog.Warn(mlog.INIT, c.tableName, "%s", msg)
			} else {
				mlog.Info(mlog.INIT, c.tableName, "%s", msg)
			}
		}
		return nil
	} else if invisible {
		// defined, invisible
		msg := fmt.Sprintf("SQL index %s is defined but not visible; index not usable until visible", def[0].name)
		if c.my.Flags.Enabled(ff.SQL_INDEX_INVISIBLE_WARN) {
			mlog.Warn(mlog.INIT, c.tableName, "%s", msg)
		} else {
			mlog.Info(mlog.INIT, c.tableName, "%s", msg)
		}

		// Returning nil makes CheckIndexes remove idx from missing list,
		// but this delete prevents idx from being used by Scan/Query.
		// If a request tries to use this idx, it'll use a missing index
		// (bad request) error response to client.
		delete(c.tc.Indexes, def[0].name)

		// Continue to validation below...
	}

	// defined + visible = USABLE
	// (or invisible but still validate)
	expectedPk := litCol(idx, true)
	if def[0].col != expectedPk {
		return fmt.Errorf("SQL index %s first column is %s, must be partition key %s", def[0].name, def[0].col, expectedPk)
	}

	if idx.SkCol != "" { // have sk
		if def[1].seq == 0 { // nonexistent
			return fmt.Errorf("SQL index %s does not cover partition key %s", def[0].name, idx.Idx.SkName)
		}
		expectedSk := litCol(idx, false)
		if def[1].col != expectedSk {
			return fmt.Errorf("SQL index %s second column is %s, must be sort key %s", def[1].name, def[1].col, expectedSk)
		}
	}

	// @todo look for missing index generated columns, too

	return nil
}

func createTable(ctx context.Context, dd *ddb.Table, my db.Node, s options, dbc *sql.DB) error {
	if !ddb.ValidTableName(my.TableName) {
		return fmt.Errorf("invalid table name")
	}

	tbl := db.NewTable(*dd, my)

	conn, err := use(ctx, dbc, tbl.Database())
	if err != nil {
		return err
	}
	defer conn.Close()

	primaryKeyDef := ""
	primaryKeyCols := ""
	switch dd.PrimaryKey.PkCode {
	case ddb.S, ddb.B:
		primaryKeyDef = fmt.Sprintf("pk varbinary(%d) NOT NULL,", s.PkLen)
	case ddb.N:
		primaryKeyDef = fmt.Sprintf("pk %s NOT NULL,", s.Number)
	default:
		return fmt.Errorf("invalid partition key type: %s", dd.PrimaryKey.PkCode)
	}

	if dd.PrimaryKey.SortKey == "" {
		primaryKeyCols = "pk"
	} else {
		switch dd.PrimaryKey.SkCode {
		case ddb.S, ddb.B:
			primaryKeyDef += fmt.Sprintf("\n  sk varbinary(%d) NOT NULL,", s.SkLen)
		case ddb.N:
			primaryKeyDef += fmt.Sprintf("\n  sk %s NOT NULL,", s.Number)
		default:
			return fmt.Errorf("invalid sort key type: %s", dd.PrimaryKey.SkCode)
		}
		primaryKeyCols = "pk, sk"
	}

	q := fmt.Sprintf(dataTableDef,
		tbl.Name,
		primaryKeyDef,
		primaryKeyCols,
	)
	if _, err := conn.ExecContext(ctx, q); err != nil {
		return err
	}
	return nil
}

// use returns a sql.Conn on the given database (USE dbName). The caller must
// quote (and escape) dbName, else this function panics. Standard practice is
// passing tbl.Database() for dbName, where tbl is a db.Table.
func use(ctx context.Context, db *sql.DB, dbName string) (*sql.Conn, error) {
	if len(dbName) < 2 || dbName[0] != '`' {
		panic("dbName not quoted: " + dbName)
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := conn.ExecContext(ctx, "USE "+dbName); err != nil {
		conn.Close()
		return nil, err
	}
	return conn, nil
}

// litCol returns the underlying column literal (not quoted or escaped) for
// the index partition (pk = true) or sort key. This is used to check columns
// from a table def that are also literals.
func litCol(idx db.Index, pk bool) (col string) {
	if pk {
		col = idxPrefix + idx.Idx.PkName
		if idx.Idx.Internal {
			col = idx.Idx.PkName
		}
	} else {
		col = idxPrefix + idx.Idx.SkName
		if idx.Idx.Internal {
			col = idx.Idx.SkName
		}
	}
	return
}
