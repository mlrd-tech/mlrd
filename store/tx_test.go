// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"testing"

	"github.com/mlrd-tech/mlrd/ddb"
	"github.com/mlrd-tech/mlrd/store"
	"github.com/mlrd-tech/mlrd/test"
	"github.com/mlrd-tech/mlrd/test/dataset"
)

func Test_Tx_MySQL(t *testing.T) {
	h := &test.Harness{
		Test:      t,
		StoreTest: true,
		DataStore: "mysql",
	}

	ds := dataset.Albums1
	albums := ds.TableName
	h.Init(ds)
	tblName, _ := h.TestTable(albums)
	ms := `begin; insert into ` + tblName + ` (pk, sk, item) VALUES ('a','a','{}')`
	tx, err := store.BeginTx(t.Context(), h.DB, ms, nil)
	h.Nil(err)
	h.Nil(tx.Commit())

	rows := []test.Row{
		{Pk: "a", Sk: "a", Item: ddb.Item{}},
	}
	h.AssertTables(albums, nil, rows)

	// Make sure Rollback actually works: this item inserted but rolled back
	ms = `begin; insert into ` + tblName + ` (pk, sk, item) VALUES ('X','X','{}')`
	tx2, err := store.BeginTx(t.Context(), h.DB, ms, nil)
	h.Nil(err)
	h.Nil(tx2.Rollback())

	h.AssertTables(albums, nil, rows) // only (a, a) not (X, X)

	// And implicit ROLLBACK when BeginTX fails
	ms = `begin; insert into ` + tblName + ` (pk, sk, item) VALUES ('b','b','{}'); omg err :-(`
	tx3, err := store.BeginTx(t.Context(), h.DB, ms, nil)
	if err == nil {
		t.Errorf("BeginTx err == nil on query error, expected err != nil")
	}
	if tx3 != nil {
		t.Errorf("BeginTx returned *Tx on error, expected nil")
	}

	h.AssertTables(albums, nil, rows) // still only (a, a)
}
