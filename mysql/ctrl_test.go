// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package mysql_test

import (
	"context"
	"database/sql"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/mlrd-tech/mlrd/config"
	"github.com/mlrd-tech/mlrd/db"
	"github.com/mlrd-tech/mlrd/limit"
	"github.com/mlrd-tech/mlrd/mysql"
	"github.com/mlrd-tech/mlrd/test"
)

func tableDef(dbc *sql.DB, tbl db.Table) string {
	var name, def string
	err := dbc.QueryRowContext(context.Background(), `SHOW CREATE TABLE `+tbl.Name).Scan(&name, &def)
	if err != nil {
		panic(err.Error())
	}
	return def + "\n" // files have trailing newline
}

func readFile(f string) string {
	bytes, err := os.ReadFile(f)
	if err != nil {
		panic(err.Error())
	}
	return string(bytes)
}

func Test_Ctrl(t *testing.T) {
	dbc, err := db.ConnectAux(test.MySQLNode("test01"), "test01")
	test.Nil(t, err)

	tables := []string{
		filepath.Join(test.Dir, "config", "test01.yaml"),
	}
	cfgs, err := config.LoadTables(test.SysConfig, tables, true)
	test.Nil(t, err)
	for tableName, tc := range cfgs {
		tc.SQL.Node = test.MySQLNode(tableName)
	}
	tc := cfgs["test01"]
	tbl1 := db.NewTable(*tc.DDB, tc.SQL.Node)

	defer func() {
		_, err := dbc.ExecContext(t.Context(), "DROP TABLE IF EXISTS "+tbl1.Name+" /*mysql.Test_Ctrl*/")
		if err != nil {
			t.Error("DROP TABLE", tbl1.Name, err)
		}
	}()

	ddl := mysql.NewDDL(tc.SQL.Node)
	test.Nil(t, ddl.Init(t.Context()))

	testStore := mysql.NewStore(tc.SQL, tc.DDB, limit.Set{}, nil)
	test.Nil(t, testStore.Init(t.Context(), ddl))

	gotDef := tableDef(dbc, tbl1)
	expectDef := readFile(filepath.Join(test.Dir, "table", "test01_mysql.sql"))
	if gotDef != expectDef {
		f, err := os.CreateTemp("", "example")
		if err != nil {
			log.Fatal(err)
		}
		defer os.Remove(f.Name()) // clean up
		if _, err := f.Write([]byte(gotDef)); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(
			"diff",
			filepath.Join(test.Dir, "table", "test01_mysql.sql"),
			f.Name(),
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(err, string(out))
		}
		t.Errorf("wrong table def:\n%s", string(out))
	}

	// Can successfully re-init same table?
	test.Nil(t, testStore.Init(t.Context(), ddl))

	// ----------------------------------------------------------------------
	// Table with TTL (internal attribute-defined index)
	tables = []string{
		filepath.Join(test.Dir, "config", "reviews.yaml"),
	}
	cfgs, err = config.LoadTables(test.SysConfig, tables, true)
	test.Nil(t, err)
	for tableName, tc := range cfgs {
		tc.SQL.Node = test.MySQLNode(tableName)
	}
	tc = cfgs["reviews"]
	tbl2 := db.NewTable(*tc.DDB, tc.SQL.Node)
	defer func() {
		_, err := dbc.ExecContext(t.Context(), "DROP TABLE IF EXISTS "+tbl2.Name+" /*mysql.Test_Ctrl*/")
		if err != nil {
			t.Error("DROP TABLE", tbl2.Name, err)
		}
	}()
	testStore = mysql.NewStore(tc.SQL, tc.DDB, limit.Set{}, nil)
	test.Nil(t, testStore.Init(t.Context(), ddl)) // first (create table)
	test.Nil(t, testStore.Init(t.Context(), ddl)) // re-init

	// ----------------------------------------------------------------------
	// Attribute/column reuse: Books has sevearl indexes on same attribs/cols
	tables = []string{
		filepath.Join(test.Dir, "config", "books.yaml"),
	}
	cfgs, err = config.LoadTables(test.SysConfig, tables, true)
	test.Nil(t, err)
	for tableName, tc := range cfgs {
		tc.SQL.Node = test.MySQLNode(tableName)
	}
	tc = cfgs["Books"]
	tbl3 := db.NewTable(*tc.DDB, tc.SQL.Node)
	defer func() {
		_, err := dbc.ExecContext(t.Context(), "DROP TABLE IF EXISTS "+tbl3.Name+" /*mysql.Test_Ctrl*/")
		if err != nil {
			t.Error("DROP TABLE", tbl3.Name, err)
		}
	}()
	testStore = mysql.NewStore(tc.SQL, tc.DDB, limit.Set{}, nil)
	test.Nil(t, testStore.Init(t.Context(), ddl)) // first (create table)
	test.Nil(t, testStore.Init(t.Context(), ddl)) // re-init

	// Create missing index on existing col, which shouldn't happen normally
	// unless someone is messing with the table def :-(
	_, err = dbc.ExecContext(t.Context(), "ALTER TABLE "+tbl3.Name+" DROP INDEX `_Author` /*mysql.Test_Ctrl*/")
	test.Nil(t, err)
	test.Nil(t, testStore.Init(t.Context(), ddl))
}
