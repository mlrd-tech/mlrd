// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package mysql_test

import (
	"testing"

	"github.com/mlrd-tech/mlrd/db"
	"github.com/mlrd-tech/mlrd/ddb"
	"github.com/mlrd-tech/mlrd/test"
	"github.com/mlrd-tech/mlrd/test/dataset"
	ds "github.com/mlrd-tech/mlrd/test/dataset"
)

func Test_Update(t *testing.T) {
	h := &test.Harness{
		Test:      t,
		StoreTest: true,
		DataStore: db.MYSQL,
	}
	h.Init(ds.Albums1)
	h.Load(ds.Albums1, false, false)

	ds := dataset.Albums1
	testTable, _ := h.TestTable(ds.TableName)
	s := h.Store(ds.TableName)

	keyItem := ddb.Item{
		"Artist": ddb.Value{ddb.S, "a"},
		"Title":  ddb.Value{ddb.S, "t"},
	}
	keyRow := test.Row{Pk: "a", Sk: "t", Item: keyItem}
	input := &ddb.WriteItem{
		TableName: testTable,
		Key:       keyItem,
		// No update expression == insert key item
	}
	h.OK(input.ParseExpressions(ds.PkAttrib, ds.SkAttrib))
	h.OK(s.UpdateOne(t.Context(), input))
	h.AssertTables(ds.TableName, nil, []test.Row{keyRow})

	h.TruncateTable(testTable)

	input.ReturnValues = ddb.UPDATED_OLD
	h.OK(input.ParseExpressions(ds.PkAttrib, ds.SkAttrib))
	_, err := s.UpdateOne(t.Context(), input)
	h.Nil(err)
	h.AssertTables(ds.TableName, nil, []test.Row{keyRow})

	h.TruncateTable(testTable)

	input.ReturnValues = ddb.UPDATED_NEW
	h.OK(input.ParseExpressions(ds.PkAttrib, ds.SkAttrib))
	_, err = s.UpdateOne(t.Context(), input)
	h.Nil(err)
	h.AssertTables(ds.TableName, nil, []test.Row{keyRow})
}
