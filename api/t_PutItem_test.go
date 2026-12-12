// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"testing"

	"github.com/mlrd-tech/mlrd/ddb"
	"github.com/mlrd-tech/mlrd/test"
	"github.com/mlrd-tech/mlrd/test/dataset"
)

func (s Suite) PutItem(h *test.Harness) (string, test.F) {
	return test.Name(), func(t *testing.T) {
		h.Load(dataset.Albums1, false, false) // start with empty tables
		ds := dataset.Albums1
		albums := ds.TableName

		w := NewWrites(ds, h.Mode, false) // writes based on mode

		// A typical PutItem: insert if item doesn't exist
		preciousTime := ds.Rows[0].Clone()
		w.Insert(preciousTime)
		h.PutItem(
			albums,
			preciousTime,
			test.WithCondition("attribute_not_exists(Artist)"),
		)
		h.AssertResult(albums)
		h.AssertTables(albums, w.ddbRows, w.sqlRows)

		// Redo same PutItem but, now that it exist, it should return a
		// condition failure and definitely not insert another row
		h.ReturnsError(h.ClientConditionFails)
		h.PutItem(
			albums,
			preciousTime,
			test.WithCondition("attribute_not_exists(Artist)"),
		)
		h.AssertResult(albums)
		h.AssertTables(albums, w.ddbRows, w.sqlRows)

		// ------------------------------------------------------------------

		// No condition -> overwrite item
		preciousTime.Item["Year"] = ddb.Value{ddb.N, "0"}  // change
		preciousTime.Item["foo"] = ddb.Value{ddb.S, "bar"} // add
		w.Update(preciousTime)
		h.PutItem(
			albums,
			preciousTime,
		)
		h.AssertResult(albums)
		h.AssertTables(albums, w.ddbRows, w.sqlRows)

		// Do it again but with ReturnValue ALL_OLD, which precludes
		// the fast path code.
		oldRow := preciousTime.Clone()
		preciousTime.Item["CD"] = ddb.Value{ddb.BOOL, true} // add
		w.Update(preciousTime)
		h.PutItem(
			albums,
			preciousTime,
			test.WithReturnValues(ddb.ALL_OLD, false), // <--
		)
		h.AssertResult(albums, oldRow)               // <--
		h.AssertTables(albums, w.ddbRows, w.sqlRows) // new row with CD:true

		// ReturnValuesOnConditionCheckFailure ALL_OLD
		h.ReturnsError(h.ClientConditionFailsWithItem(preciousTime.Item))
		h.PutItem(
			albums,
			preciousTime,
			test.WithCondition("attribute_not_exists(Artist)"),
			test.WithReturnValues(ddb.ALL_OLD, true), // <--
		)
		h.AssertResult(albums)
		h.AssertTables(albums, w.ddbRows, w.sqlRows)

		// The Madonna item doesn't exist, so q1 and q2 will both fail in
		// mysql/Store.checkWriteCondition, causing the condition check against
		// an empty item, and that passes because attribute_not_exists = true
		// on an empty item, so row is inserted.
		madonna1 := dataset.Madonna80s.Rows[1]
		w.Insert(madonna1)
		h.PutItem(
			albums,
			madonna1,
			test.WithCondition("attribute_not_exists(nop)"),
		)
		h.AssertResult(albums)
		h.AssertTables(albums, w.ddbRows, w.sqlRows)
	}
}
