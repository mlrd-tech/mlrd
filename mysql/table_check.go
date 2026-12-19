// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package mysql

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/mlrd-tech/mlrd/db"
	"github.com/mlrd-tech/mlrd/ddb"
	"github.com/mlrd-tech/mlrd/ff"
	"github.com/mlrd-tech/mlrd/mlog"
)

const dataTableDef = `CREATE TABLE IF NOT EXISTS %s (
  %s
  item json NOT NULL,
  d tinyint unsigned NULL DEFAULT NULL,
  v bigint unsigned NOT NULL DEFAULT 1,%s
  PRIMARY KEY (%s),
  INDEX (d)%s
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin`

const (
	addColumn = `%s %s GENERATED ALWAYS AS (%s) %s`
	addIndex  = `INDEX %s (%s)`
)

var idxPrefix = `_`

func (s *Store) Table() (string, string) {
	primaryKeyDef := ""
	primaryKeyCols := ""
	switch s.ddb.PrimaryKey.PkCode {
	case ddb.S, ddb.B:
		primaryKeyDef = fmt.Sprintf("pk varbinary(%d) NOT NULL,", s.storage.PkLen)
	case ddb.N:
		primaryKeyDef = fmt.Sprintf("pk %s NOT NULL,", s.storage.Number)
	default:
		panic(fmt.Sprintf("invalid partition key type: %s", s.ddb.PrimaryKey.PkCode))
	}

	if s.ddb.PrimaryKey.SortKey == "" {
		primaryKeyCols = "pk"
	} else {
		switch s.ddb.PrimaryKey.SkCode {
		case ddb.S, ddb.B:
			primaryKeyDef += fmt.Sprintf("\n  sk varbinary(%d) NOT NULL,", s.storage.SkLen)
		case ddb.N:
			primaryKeyDef += fmt.Sprintf("\n  sk %s NOT NULL,", s.storage.Number)
		default:
			panic(fmt.Sprintf("invalid sort key type: %s", s.ddb.PrimaryKey.SkCode))
		}
		primaryKeyCols = "pk, sk"
	}

	secondaryIdx := s.allIndexes()
	delete(secondaryIdx, PRIMARY_KEY)

	cols, idxs, err := s.indexDef(
		false,
		map[string]colDef{
			"pk":   {name: "pk", key: "PRIMARY"},
			"sk":   {name: "sk", key: "PRIMARY"},
			"item": {name: "item"},
			"d":    {name: "d", key: "d"},
			"v":    {name: "v"},
		},
		secondaryIdx,
	)
	if err != nil {
		panic(err.Error())
	}
	if cols != "" {
		cols = "\n  " + cols + ","
	}
	if idxs != "" {
		idxs = ",\n  " + idxs
	}

	def := fmt.Sprintf(dataTableDef,
		s.tbl.Name,
		primaryKeyDef,
		cols,
		primaryKeyCols,
		idxs,
	)

	return s.tbl.String(), def
}

func (s *Store) AlterIndex(bool, *ddb.Index, db.DDL) error {
	return nil
}

func (s *Store) CheckTable(ctx context.Context, ddl db.DDL) error {
	if !ddb.ValidTableName(s.my.TableName) {
		return fmt.Errorf("invalid table name: %s", s.my.TableName)
	}

	exists, err := s.tbl.Exists(s.db)
	if err != nil {
		return err
	}
	if !exists {
		if s.my.Flags.Enabled(ff.SQL_CREATE_TABLE) && ddl != nil {
			_, def := s.Table()
			return ddl.Exec(ctx, s.tbl, def)
		}
		return fmt.Errorf("table does not exist: %s", s.tbl)
	}

	cols, err := s.checkColumns(ctx)
	if err != nil {
		return err
	}

	if s.my.Flags.Enabled(ff.SQL_CHECK_INDEXES) {
		missingIdx, err := s.checkIndexes(ctx)
		if err != nil {
			return err
		}
		if len(missingIdx) > 0 {
			if s.my.Flags.Enabled(ff.SQL_CREATE_INDEXES) && ddl != nil {
				colDef, idxDef, err := s.indexDef(true, cols, missingIdx)
				if err != nil {
					return err
				}
				if colDef != "" {
					if err := ddl.Exec(ctx, s.tbl, colDef); err != nil {
						return err
					}
				}
				if idxDef != "" {
					if err := ddl.Exec(ctx, s.tbl, idxDef); err != nil {
						return err
					}
				}
			} else {
				names := strings.Join(slices.Collect(maps.Keys(missingIdx)), ", ")
				return fmt.Errorf("missing indexes %s", names)
			}
		}
	}

	return nil
}

func (s *Store) checkColumns(ctx context.Context) (map[string]colDef, error) {
	// Get metadata on all columns (type, size, etc.). This implicitly checks
	// that the table exists: it does if there's at least 1 col.
	cols, err := s.tableCols(ctx)
	if err != nil {
		return nil, err
	}
	if len(cols) == 0 {
		return nil, ErrTableDoesNotExist
	}

	hasSK := s.ddb.PrimaryKey.SortKey != ""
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
				code = s.ddb.PrimaryKey.PkCode
				size = int(s.storage.PkLen)
			} else {
				hassk = true
				code = s.ddb.PrimaryKey.SkCode
				size = int(s.storage.SkLen)
			}

			colType := fmt.Sprintf("varbinary(%d)", size)
			if code == ddb.N {
				colType = strings.ReplaceAll(strings.ToLower(s.storage.Number), " ", "")
			}

			// Both pk and sk must be varbinary or Number type and NOT NULL
			if strings.ToLower(col.dataType) != colType {
				return nil, fmt.Errorf("invalid %s column: data type %s, must be %s", col.name, strings.ToLower(col.dataType), colType)
			}
			if strings.ToLower(col.nullable) != "no" {
				return nil, fmt.Errorf("invalid %s column: is nullable, must be NOT NULL", col.name)
			}

			// pk must be 2048 bytes, sk 1024, or as configured
			if code != ddb.N && col.octetLen != size {
				return nil, fmt.Errorf("invalid %s column: octet length %d, must be %d", col.name, col.octetLen, s.storage.PkLen)
			}

			// Must be part of primary key
			if strings.ToLower(col.key) != "pri" {
				return nil, fmt.Errorf("invalid %s column: must be primary col.key", col.name)
			}

			if col.name == "sk" && !hasSK {
				return nil, fmt.Errorf("table %s must not have sk column beuse DynamoDB primary col.key does not have a sort col.key", s.my.TableName)
			}
		case "item":
			hasitem = true
			if strings.ToLower(col.dataType) != `json` {
				return nil, fmt.Errorf("item column wrong type: %s, must be json", col.dataType)
			}
			if strings.ToLower(col.nullable) != "no" {
				return nil, fmt.Errorf("invalid %s column: is nullable, must be NOT NULL", col.name)
			}
			// default:
			//	cols[col.name] = col
		}
	}

	if !haspk {
		return nil, fmt.Errorf("missing pk column")
	}
	if hasSK && !hassk {
		return nil, fmt.Errorf("missing sk column")
	}
	if !hasitem {
		return nil, fmt.Errorf("missing item column")
	}

	return cols, err
}

const descTable = `SELECT COLUMN_NAME, COLUMN_TYPE, COALESCE(CHARACTER_OCTET_LENGTH, 0) LEN, IS_NULLABLE, COLUMN_KEY, COALESCE(GENERATION_EXPRESSION, '') EXPR FROM INFORMATION_SCHEMA.COLUMNS WHERE TABLE_SCHEMA=? AND TABLE_NAME=?`

type colDef struct {
	name     string
	dataType string
	octetLen int
	nullable string
	key      string
	expr     string
}

func (s *Store) tableCols(ctx context.Context) (map[string]colDef, error) {
	cols := map[string]colDef{}
	rows, err := s.db.QueryContext(ctx, descTable, s.my.Db, s.my.TableName)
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

const idxQuery = `SELECT index_name, COALESCE(column_name, '') AS col_name, seq_in_index, nullable, index_type, is_visible FROM information_schema.statistics WHERE table_schema=? AND table_name=? ORDER BY index_name, seq_in_index`

type idx struct {
	name     string
	col      string
	seq      int
	nullable string
	idxtype  string
	visible  string
}

func (s *Store) allIndexes() map[string]db.Index {
	idx := mapIndexes(s.ddb, nil)
	for _, k := range slices.Collect(maps.Keys(idx)) {
		if idx[k].Idx.Internal {
			continue
		}
		idx[idxPrefix+k] = idx[k]
		delete(idx, k)
	}
	return idx
}

func (s *Store) checkIndexes(ctx context.Context) (map[string]db.Index, error) {
	mlog.Debug(mlog.INIT, s.ddb.TableName, "db.MySQL.CheckIndexes")
	rows, err := s.db.QueryContext(ctx, idxQuery, s.my.Db, s.my.TableName)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	// Presume PK and all secondary idx are missing until positively proven
	// that they exist and are correct, then mark off the list
	havePrimaryKey := false
	missing := s.allIndexes()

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
				if err := s.checkIdx(def, missing); err != nil {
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
			if err := s.checkIdx(def, missing); err != nil {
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
		if err := s.checkIdx(def, missing); err != nil {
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

func (s *Store) checkIdx(def [2]idx, all map[string]db.Index) error {
	mlog.Debug(mlog.INIT, s.ddb.TableName, "idx: %+v", def)
	switch def[0].name {
	case `PRIMARY`:
		if s.ddb.PrimaryKey.SortKey != "" { // have sk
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
			mlog.Debug(mlog.INIT, s.ddb.TableName, "invisible idx: %+v", def)
		} else { // not defined, visible
			msg := fmt.Sprintf("SQL index %s is visible but not defined in ddb.indexes; index not usable until defined", def[0].name)
			mlog.Warn(mlog.INIT, s.ddb.TableName, "%s", msg)
		}
		return nil
	} else if invisible {
		// defined, invisible
		msg := fmt.Sprintf("SQL index %s is defined but not visible; index not usable until visible", def[0].name)
		mlog.Warn(mlog.INIT, s.ddb.TableName, "%s", msg)

		// Returning nil makes checkIndexes remove idx from missing list,
		// but this delete prevents idx from being used by Scan/Query.
		// If a request tries to use this idx, it'll use a missing index
		// (bad request) error response to client.
		delete(s.ddb.Indexes, def[0].name)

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

func (s *Store) indexDef(alter bool, cols map[string]colDef, missingIdx map[string]db.Index) (string, string, error) {
	var colStmt, idxStmt string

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

		varbinary := fmt.Sprintf("VARBINARY(%d)", s.storage.PkLen)
		storedOrVirtual := "STORED" // default
		if s.storage.VGC {
			storedOrVirtual = "VIRTUAL"
		}

		stmt := make([]string, 0, len(sortedColNames))
		for _, name := range sortedColNames {
			// ~~
			// ~~ DO NOT use name in SQL! It's a column literal name!
			// ~~ Use ONLY idx.col, which is safe idx.PkCol or idx.SkCol!
			// ~~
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
				colType = s.storage.Number
				colDef = `JSON_VALUE(item, '` + idx.jp + `' RETURNING ` + colType + `)`
			case ddb.B:
				colType = varbinary
				colDef = `FROM_BASE64(JSON_VALUE(item, '` + idx.jp + `' RETURNING CHAR))`
			}
			s := fmt.Sprintf(addColumn, idx.col, colType, colDef, storedOrVirtual)
			if alter {
				if idx.after != "" {
					s += " AFTER " + idx.after
				}
				stmt = append(stmt, "ADD COLUMN "+s)
			} else {
				stmt = append(stmt, s)
			}
		}
		if alter {
			colStmt = "ALTER TABLE " + s.tbl.Name + " " + strings.Join(stmt, ", ")
		} else {
			colStmt = strings.Join(stmt, ",\n  ")
		}
	}

	// ----------------------------------------------------------------------
	// 2. Create secondary indexes on the generated columns

	if len(missingIdx) > 0 {
		stmt := make([]string, len(missingIdx))
		i := 0
		for _, idx := range missingIdx {
			var a string
			if idx.PkCode != ddb.N {
				a = fmt.Sprintf("%s(%d)", idx.PkCol, s.storage.PkLen)
			} else {
				a = fmt.Sprintf("%s", idx.PkCol)
			}
			if idx.SkCol != "" {
				if idx.SkCode != ddb.N {
					a += fmt.Sprintf(", %s(%d)", idx.SkCol, s.storage.SkLen)
				} else {
					a += fmt.Sprintf(", %s", idx.SkCol)
				}
			}
			//for _, k := range idx.Included {
			//	a += fmt.Sprintf(", %s", db.Ident(idxPrefix+k.Col))
			//}
			s := fmt.Sprintf(addIndex, idx.Name, a)
			if alter {
				stmt[i] = "ADD " + s
			} else {
				stmt[i] = s
			}
			i++
		}
		if alter {
			idxStmt = "ALTER TABLE " + s.tbl.Name + " " + strings.Join(stmt, ", ")
		} else {
			idxStmt = strings.Join(stmt, ",\n  ")
		}
	}

	return colStmt, idxStmt, nil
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
