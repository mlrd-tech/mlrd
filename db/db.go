// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

// Package db provides lower-level mlrd database interfaces and functions.
// The conceptual stack is: sql.DB -> mlrd/db -> mlrd/store. As it's lower-
// level, this package handles differences between MySQL, Postgres, and other
// solutions mlrd might support.
package db

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/base64"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"

	"github.com/mlrd-tech/mlrd/ddb"
)

// Table is a low-level descriptor for background work, never API/client work.
// (For the latter, config.Table and/or ddb.Table are used.) DataTable is the
// most important field: it'
type Table struct {
	DDB     string // API tableName for logging, not quoted or escaped
	Name    string // SQL table name, db-qualifed and ANSI-quoted
	PriCols string // "pk, ''" or "pk, sk"
	Pk      KeyColumn
	Sk      KeyColumn
}

func NewTable(dd ddb.Table, sql Node) Table {
	pk := KeyColumn{Name: "pk", Code: dd.PrimaryKey.PkCode}
	var sk KeyColumn
	var priCols string
	if dd.PrimaryKey.SortKey != "" {
		priCols = "pk, sk"
		sk = KeyColumn{Name: "sk", Code: dd.PrimaryKey.SkCode}
	} else {
		priCols = "pk, NULL" // NULL -> PK[1] = nil
	}

	// Database and table names cannot contain ", and caller should have called
	// ValidTableName first, so it's safe here to wrap in " without escaping "
	// because none should exist, but to prevent SQL injection...
	if !ddb.ValidTableName(sql.Db) || !ddb.ValidTableName(sql.TableName) {
		panic("NewTable: invalid db or table: " + sql.Db + " " + sql.TableName)
	}
	dataTable := "`" + sql.Db + "`.`" + sql.TableName + "`"

	return Table{
		DDB:     dd.TableName,
		Name:    dataTable,
		PriCols: priCols,
		Pk:      pk,
		Sk:      sk,
	}
}

func NewInternalTable(name string, tbl Table) Table {
	it := tbl // copy
	n := identSplit.FindStringIndex(tbl.Name)
	dot := n[0] + 1
	tblName := tbl.Name[dot+2 : len(tbl.Name)-1]
	it.Name = tbl.Name[0:dot+1] + "`_$" + name + `_` + tblName + "`"
	return it
}

func (tbl Table) String() string { return tbl.Name }

func (tbl Table) Database() string {
	n := identSplit.FindStringIndex(tbl.Name)
	dot := n[0] + 1
	return tbl.Name[:dot]
}

func (tbl Table) Table() string {
	n := identSplit.FindStringIndex(tbl.Name)
	dot := n[0] + 1
	return tbl.Name[dot+1:]
}

func (tbl Table) Exists(db *sql.DB) (bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var n int
	err := db.QueryRowContext(ctx, `SELECT 1 FROM `+tbl.Name+` LIMIT 0`).Scan(&n)
	if err != nil {
		if err == sql.ErrNoRows {
			return true, nil // exists, empty
		}
		if mysqlErrorCode(err) == 1146 { // ER_NO_SUCH_TABLE
			return false, nil // does not exist
		}
		return false, err // other error
	}
	return true, nil // exists
}

func mysqlErrorCode(err error) uint16 {
	if val, ok := err.(*mysql.MySQLError); ok {
		return val.Number
	}
	return 0 // not a mysql error
}

var (
	identEscape = strings.NewReplacer("`", "``")
	identSplit  = regexp.MustCompile("`.`")
)

func Ident(s string) string {
	return "`" + identEscape.Replace(s) + "`"
}

type KeyColumn struct {
	Name string   // literal, not quoted, for use as attribute alias
	Code ddb.Code // ZERO for sk when table doesn't have sk
	s    string
	n    ddb.Number
	b    []byte
}

var (
	_ sql.Scanner   = &KeyColumn{}
	_ driver.Valuer = &KeyColumn{}
)

func (k KeyColumn) New() KeyColumn {
	return KeyColumn{
		Name: k.Name,
		Code: k.Code,
	}
}

func (k *KeyColumn) Scan(src any) error {
	if src == nil || k.Code == ddb.ZERO {
		return nil
	}
	b, ok := src.([]byte)
	if !ok {
		return fmt.Errorf("not []byte (string)")
	}
	switch k.Code {
	case ddb.S:
		k.s = string(b)
	case ddb.N:
		var err error
		k.n, err = ddb.NewNumber(string(b))
		if err != nil {
			return err
		}
	case ddb.B:
		// Remember: "Reference types such as []byte are only valid until the
		// next call to Scan and should not be retained. [Underlying] memory
		// is owned by the driver. If retention is necessary, copy their values
		// before the next call to Scan Scanner values.
		// https://pkg.go.dev/database/sql#Scanner
		k.b = make([]byte, len(b))
		copy(k.b, b)
	}
	return nil
}

func (k *KeyColumn) Value() (driver.Value, error) {
	switch k.Code {
	case ddb.S:
		return k.s, nil
	case ddb.N:
		return k.n, nil
	case ddb.B:
		return k.b, nil
	}
	return nil, nil
}

func (k *KeyColumn) String() string {
	switch k.Code {
	case ddb.S:
		return k.s
	case ddb.N:
		return k.n.String()
	case ddb.B:
		return base64.StdEncoding.EncodeToString(k.b)
	}
	return ""
}

type A2K struct {
	Column string
	Code   ddb.Code
}

type Amap map[string]A2K

var _ ddb.Indexer = (Amap)(nil)

func (a Amap) Column(attrib string) (string, ddb.Code) {
	m := a[attrib]
	return m.Column, m.Code
}

// Index represents an SQL index for user-defined indexes (primary key and all
// secondary indexes) and most internal indexes (e.g. TTL index, but not index
// on column d). Except for the primary key, all column names  are ANSI-quoted
// and escaped for direct use in strings like "ORDER BY " + ASC.
type Index struct {
	Name       string   // PRIMARY | "_ISBN"
	PkCol      string   // pk      | "_ISBN"
	PkCode     ddb.Code // ddb.S   | ddb.S
	SkCol      string
	SkCode     ddb.Code
	ASC        string     // pk      | "_title"
	DESC       string     // pk DESC | "_title" DESC
	PrimaryKey *Index     // nil ? primary key : secondary index
	Idx        *ddb.Index // underlying index defintion
}

func NewIndex(name string, def *ddb.Index, pri *Index, prefix string, k2c Amap) (idx Index) {
	// Partition key
	if pri == nil {
		idx.Name = "PRIMARY"
		idx.PkCol = "pk"
	} else {
		idx.PrimaryKey = pri // secondary indexes need primary key for Walk
		idx.Name = Ident(prefix + name)
		idx.PkCol = Ident(prefix + def.PkName)
	}
	idx.Idx = def // underlying DDB index
	idx.PkCode = def.PkCode
	if k2c != nil {
		k2c[def.PkName] = A2K{
			Column: idx.PkCol,
			Code:   idx.PkCode,
		}
	}

	// Sort key (optional)
	if def.SkName != "" {
		if pri == nil {
			idx.SkCol = "sk"
		} else {
			idx.SkCol = Ident(prefix + def.SkName)
		}
		idx.SkCode = def.SkCode
		if k2c != nil {
			k2c[def.SkName] = A2K{
				Column: idx.SkCol,
				Code:   idx.SkCode,
			}
		}
	}

	// ORDER BY clauses
	if pri == nil {
		idx.ASC = "pk"
		idx.DESC = "pk DESC"
		if def.SkName != "" {
			idx.ASC += ", sk"
			idx.DESC += ", sk DESC"
		}
	} else {
		idx.ASC = fmt.Sprintf("%s", idx.PkCol)
		idx.DESC = fmt.Sprintf("%s DESC", idx.PkCol)
		if def.SkName != "" {
			idx.ASC += fmt.Sprintf(", %s", idx.SkCol)
			idx.DESC += fmt.Sprintf(", %s DESC", idx.SkCol)
		}
		idx.ASC += ", pk"
		idx.DESC += ", pk DESC"
		if pri.SkCol != "" {
			idx.ASC += ", sk"
			idx.DESC += ", sk DESC"
		}
	}

	return
}

func (idx *Index) Values(item ddb.Item, primary bool) []any {
	return idx.Idx.Values(item, primary)
}

func (idx *Index) Scanners() ([]string, []string, []KeyColumn) {
	n := 2
	if idx.PrimaryKey != nil {
		n = 4
	}
	attribs := make([]string, 0, n)
	cols := make([]string, 0, n)
	k := make([]KeyColumn, 0, n)
	k = append(k, KeyColumn{
		Name: idx.Idx.PkName,
		Code: idx.Idx.PkCode,
	})
	cols = append(cols, idx.PkCol)
	attribs = append(attribs, idx.Idx.PkName)
	if idx.SkCol != "" {
		k = append(k, KeyColumn{
			Name: idx.Idx.SkName,
			Code: idx.Idx.SkCode,
		})
		cols = append(cols, idx.SkCol)
		attribs = append(attribs, idx.Idx.SkName)
	}
	if n == 4 {
		pri := idx.PrimaryKey
		k = append(k, KeyColumn{
			Name: pri.Idx.PkName,
			Code: pri.Idx.PkCode,
		})
		cols = append(cols, pri.PkCol)
		attribs = append(attribs, pri.Idx.PkName)
		if pri.SkCol != "" {
			k = append(k, KeyColumn{
				Name: pri.Idx.SkName,
				Code: pri.Idx.SkCode,
			})
			cols = append(cols, pri.SkCol)
			attribs = append(attribs, pri.Idx.SkName)
		}
	}
	return attribs, cols, k
}

func (idx *Index) Walk(reverse bool) string {
	cmp := ">" // forward/ascending
	if reverse {
		cmp = "<" // reverse/descending
	}

	pri := idx.PrimaryKey
	if pri == nil { // this is primary key
		if idx.SkCol == "" {
			return "pk " + cmp + "?"
		}
		return "(pk=? AND sk" + cmp + "?) OR (pk" + cmp + "?)"
	}

	// ----------------------------------------------------------------------
	// Secondary index
	// ~~
	// ~~ CRITICAL
	// ~~
	// Secondary index are _not_ unique in DDB, so the whole primary key must
	// be included in the walk SQL (and returned with the items); anything
	// less is provably wrong.
	idxSk := !idx.SkCode.IsZero()
	priSk := !pri.SkCode.IsZero()
	switch {
	case idxSk && priSk:
		return fmt.Sprintf("(%s=? AND %s=? AND %s=? AND %s%s?) OR (%s=? AND %s=? AND %s%s?) OR (%s=? AND %s%s?) OR (%s%s?)",
			idx.PkCol, idx.SkCol, pri.PkCol, pri.SkCol, cmp,
			idx.PkCol, idx.SkCol, pri.PkCol, cmp,
			idx.PkCol, idx.SkCol, cmp,
			idx.PkCol, cmp,
		)
	case idxSk && !priSk:
		return fmt.Sprintf("(%s=? AND %s=? AND %s%s?) OR (%s=? AND %s%s?) OR (%s%s?)",
			idx.PkCol, idx.SkCol, pri.PkCol, cmp,
			idx.PkCol, idx.SkCol, cmp,
			idx.PkCol, cmp,
		)
	case !idxSk && priSk:
		return fmt.Sprintf("(%s=? AND %s=? AND %s%s?) OR (%s=? AND %s%s?) OR (%s%s?)",
			idx.PkCol, pri.PkCol, pri.SkCol, cmp,
			idx.PkCol, pri.PkCol, cmp,
			idx.PkCol, cmp,
		)
	case !idxSk && !priSk:
		return fmt.Sprintf("(%s=? AND %s%s?) OR (%s%s?)",
			idx.PkCol, pri.PkCol, cmp,
			idx.PkCol, cmp,
		)
	}

	panic("impossible secondary index walk")
}

type DDL interface {
	Init(context.Context) error
	Exec(context.Context, Table, string) error
	DropTable(context.Context, Table) error
}

const (
	MYSQL    = `mysql`
	POSTGRES = `postgres`
)

const (
	DEFAULT_DB       = "mlrd"
	DEFAULT_USER     = "mlrd"
	DEFAULT_HOST     = "127.0.0.1:3306"
	DEFAULT_MAX_CONN = 100
	DEFAULT_MAX_IDLE = 100
)
