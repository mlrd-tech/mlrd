// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"testing"

	"github.com/mlrd-tech/mlrd/ddb"
	"github.com/mlrd-tech/mlrd/test"
	"github.com/mlrd-tech/mlrd/test/dataset"
)

func (s Suite) GetItem_Empty(h *test.Harness) (string, test.F) {
	return test.Name(), func(*testing.T) {
		ds := dataset.EmptyPk
		h.Load(ds, false, false)
		table := ds.TableName
		w := NewWrites(ds, h.Mode, false) // writes based on mode

		newRow := test.Row{
			Pk: "a",
			Item: ddb.Item{
				"Id":        ddb.Value{ddb.S, "a"},
				"emptyList": ddb.Value{ddb.L, []ddb.Value{}},
				"emptyMap":  ddb.Value{ddb.M, ddb.Item{}},
				"LeM":       ddb.Value{ddb.L, []ddb.Value{{ddb.M, ddb.Item{}}}},
				"LeL":       ddb.Value{ddb.L, []ddb.Value{{ddb.L, []ddb.Value{}}}},
			},
		}
		w.Insert(newRow)
		h.PutItem(table, newRow)
		h.AssertTables(table, w.ddbRows, w.sqlRows)

		h.GetItem(table, newRow)
		h.AssertResult(table, newRow)

		h.GetItem(table, newRow, test.WithProjection("emptyList, emptyMap, LeM, LeL, Id"))
		h.AssertResult(table, newRow)

		h.GetItem(table, newRow, test.WithProjection("emptyList[0], emptyMap, LeM, LeL, Id"))
		empties := newRow.Clone()
		delete(empties.Item, "emptyList")
		h.AssertResult(table, empties)

		h.GetItem(table, newRow, test.WithProjection("emptyList[0], emptyMap.x, LeM, LeL, Id"))
		delete(empties.Item, "emptyMap")
		h.AssertResult(table, empties)

		h.GetItem(table, newRow, test.WithProjection("emptyList[0], emptyMap.x, LeM[0], LeL, Id"))
		h.AssertResult(table, empties)

		h.GetItem(table, newRow, test.WithProjection("emptyList[0], emptyMap.b, LeM[0].x, LeL, Id"))
		delete(empties.Item, "LeM")
		h.AssertResult(table, empties)
	}
}
