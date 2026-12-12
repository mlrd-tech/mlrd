// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"strings"
	"testing"

	"github.com/go-test/deep"
	"github.com/mlrd-tech/dt"
	"github.com/mlrd-tech/mlrd/config"
	"github.com/mlrd-tech/mlrd/ddb"
	"github.com/mlrd-tech/mlrd/metrics"
	"github.com/mlrd-tech/mlrd/test"
	"github.com/mlrd-tech/mlrd/test/dataset"
)

func (s Suite) UpdateItem(h *test.Harness) (string, test.F) {
	return test.Name(), func(t *testing.T) {
		writeDDB, writeSQL := W(h.Mode)
		h.Load(dataset.Albums1, writeDDB, writeSQL)
		ds := dataset.Albums1
		albums := ds.TableName

		w := NewWrites(ds, h.Mode, true) // writes based on mode

		// Item doesn't have Rank attribute, so change is:
		//   {} -> {Rank:1}
		radioHead := ds.Rows[1].Clone()
		radioHead.Item["Rank"] = ddb.Value{ddb.N, "1"}
		w.Update(radioHead)
		h.UpdateItem(
			albums,
			radioHead,
			"SET #r = :r",
			test.Alias("#r", "Rank"),
			test.Value(test.V(":r", ddb.N, "1")),
		)
		h.AssertResult(albums)
		h.AssertTables(albums, w.ddbRows, w.sqlRows)

		// Update item that exists: attribute_exists(Artist). This invokes the
		// FAST PATH: no trx, just an UPDATE and check rows found = 1. If not,
		// then condition fails. But rows found not an issue here because Rank
		// changes (1 -> 2) so a row is found and affected, but see next test.
		radioHead.Item["Rank"] = ddb.Value{ddb.N, "2"}
		w.Update(radioHead)
		h.UpdateItem(
			albums,
			radioHead,
			"SET #r = :r",
			test.Alias("#r", "Rank"),
			test.Value(test.V(":r", ddb.N, "2")), // 1 -> 2
			test.WithCondition("attribute_exists(Artist)"),
		)
		h.AssertResult(albums)
		h.AssertTables(albums, w.ddbRows, w.sqlRows)

		// ~~ CRITICAL TEST: clientFoundRows
		// No-op update: Rank=2 already from above, so same update -> no change.
		// This functionality and relies on clientFoundRows=true because the update
		// is a no-op so rows affected would be zero (cond fails) but rows found = 1,
		// which makes cond pass.
		h.UpdateItem(
			albums,
			radioHead,
			"SET #r = :r",
			test.Alias("#r", "Rank"),
			test.Value(test.V(":r", ddb.N, "2")), // no change
			test.WithCondition("attribute_exists(Artist)"), // true, pass
		)
		h.AssertResult(albums)
		h.AssertTables(albums, w.ddbRows, w.sqlRows)

		// Update item that does NOT exist. A little silly (app intentionally
		// wants an upsert?), but nevertheless the condition should fail here.
		// So do _not_ change radioHead.Item or call row.Update because update
		// doesn't happen.
		h.ReturnsError(h.ClientConditionFails) // expect the failure
		h.UpdateItem(
			albums,
			radioHead,
			"SET #r = :r",
			test.Alias("#r", "Rank"),
			test.Value(test.V(":r", ddb.N, "99")), // <-- doesn't happen
			test.WithCondition("attribute_not_exists(Artist)"),
		)
		h.AssertResult(albums)
		h.AssertTables(albums, w.ddbRows, w.sqlRows)

		// A "complex" condition to make sure SQL handles it correctly.
		// Similar to previous but the "OR Rank=2" makes it true.
		radioHead.Item["Rank"] = ddb.Value{ddb.N, "123"}
		w.Update(radioHead)
		h.UpdateItem(
			albums,
			radioHead,
			"SET #r = :r",
			test.Alias("#r", "Rank"),
			dt.M(":r", dt.N("123"), ":n", dt.N("2")),
			test.WithCondition("attribute_not_exists(Artist) OR #r=:n"),
		)
		h.AssertResult(albums)
		h.AssertTables(albums, w.ddbRows, w.sqlRows)

		// Nothing special about r = (r - 122) except the superfluous ():
		// they're a bit of a challenge for the single-pass lexer, but it works
		radioHead.Item["Rank"] = ddb.Value{ddb.N, "1"} // = 123 - 122
		w.Update(radioHead)
		h.UpdateItem(
			albums,
			radioHead,
			"SET #r = (#r - :r)",
			test.Alias("#r", "Rank"),
			test.Value(test.V(":r", ddb.N, "122")),
		)
		h.AssertResult(albums)
		h.AssertTables(albums, w.ddbRows, w.sqlRows)

		// --

		// ~~ CRITICAL TEST: upsert
		// Update creates the item if doesn't exist and then it applies the
		// updates (to zero values). This item doesn't exist, so it's created
		// and then Year is set.
		madonna83 := test.GetRow(dataset.Madonna80s, "Year", "1983")
		w.Insert(madonna83)
		h.UpdateItem(
			albums,
			madonna83,
			"SET #y = :v",
			test.Alias("#y", "Year"),
			dt.M(":v", dt.N("1983")),
		)
		h.AssertTables(albums, w.ddbRows, w.sqlRows)

		// ~~ CRITICAL TEST: NULL logic
		// Not-equal (<>) is _true_ when path does not exists. In SQL this is
		// would _not_ match because null value -> null result. So IFNULL(A<>:v, TRUE)
		// is used. This item doesn't exist yet, but the cond will compare
		// against the empty item {} and pass, then item is upserted and update
		// applied: Year=1984.
		madonna84 := test.GetRow(dataset.Madonna80s, "Year", "1984").Clone()
		w.Insert(madonna84)
		h.UpdateItem(
			albums,
			madonna84,
			"SET #y = :v",
			test.Alias("#y", "Year"),
			dt.M(":v", dt.N("1984")),
			test.WithCondition("x <> :v"), // true, cond passes
		)
		h.AssertTables(albums, w.ddbRows, w.sqlRows)

		// Update with two operands
		madonna84.Item["Year"] = ddb.Value{ddb.N, "1985"}
		w.Update(madonna84)
		h.UpdateItem(
			albums,
			madonna84,
			"SET #y=#y+:n", // 1984 -> 1985
			test.Alias("#y", "Year"),
			dt.M(":n", dt.N("1")),
		)
		h.AssertTables(albums, w.ddbRows, w.sqlRows)

		// Do it again but more realistically: item must exist
		madonna84.Item["Year"] = ddb.Value{ddb.N, "1986"}
		w.Update(madonna84)
		h.UpdateItem(
			albums,
			madonna84,
			"SET #y=#y+:n", // 1985 -> 1986
			test.Alias("#y", "Year"),
			dt.M(":n", dt.N("1")),
			test.WithCondition("attribute_exists(Artist)"),
		)
		h.AssertTables(albums, w.ddbRows, w.sqlRows)

		testTable, _ := h.TestTable(albums)
		tm := h.API.Metrics(testTable)
		tm.Reset()

		// Preclude fast path by adding 2nd condition. Both cond pass but it's
		// checked in a trx. This also tests a former optimization turned bug:
		// before row materialization, ddb.NewConditionExpr used to change
		// attribute_exists(pk) => 1, which is trivially true in SQL. That used
		// to work because row = item always, but now row can = {} (empty item)
		// so 1 would be false-positive: pk does _not_ exist in {}, but the
		// real SQL expression, JSON_CONTAINS_PATH(pk), is correct: FALSE.
		madonna84.Item["TrackCount"] = ddb.Value{ddb.N, "8"}
		w.Update(madonna84)
		h.UpdateItem(
			albums,
			madonna84,
			"SET TrackCount = :n", // 1985 -> 1986
			test.Alias("#y", "Year"),
			dt.M(":n", dt.N("8"), ":y", dt.N("1986")),
			test.WithCondition("attribute_exists(Artist) AND #y=:y"),
		)
		h.AssertTables(albums, w.ddbRows, w.sqlRows)

		// Double check that fast path not followed by checking metrics:
		// SQLUdpateEX is the only update fast path, so it should be 0, and
		// therefore SQLCheckCond (the normal path) should be 1.
		gotm := tm.Get(metrics.SQLUpdate, metrics.SQLUpdateEX, metrics.SQLCheckCond, metrics.SQLItemNE)
		var expectm []int64
		if h.Mode > config.MODE_2_SYNC {
			expectm = []int64{1, 0, 1, 0}
		} else {
			expectm = []int64{0, 0, 0, 0}
		}
		if diff := deep.Equal(gotm, expectm); diff != nil {
			t.Logf("got metrics: %v", gotm)
			t.Errorf("metrics: %v", diff)
		}
	}
}

func (s Suite) UpdateItem_List_Append(h *test.Harness) (string, test.F) {
	return test.Name(), func(t *testing.T) {
		writeDDB, writeSQL := W(h.Mode)
		h.Load(dataset.Albums1, writeDDB, writeSQL)
		ds := dataset.Albums1
		albums := ds.TableName
		radioHead := test.GetRow(ds, "Artist", "Radio Head").Clone()
		w := NewWrites(ds, h.Mode, true) // writes based on mode

		okComputerTracks := []string{
			"Airbag",
			"Paranoid Android",
			"Subterranean Homesick Alien",
			"Exit Music (For a Film)",
			"Let Down",
			"Karma Police",
			"Fitter Happier",
			"Electioneering",
			"Climbing Up the Walls",
			"No Surprises",
			"Lucky",
			"The Tourist",
		}
		tracks1_6 := test.List(okComputerTracks[0:6])
		radioHead.Item["Tracks"] = ddb.Value{ddb.L, tracks1_6}
		w.Update(radioHead)

		// Tracks attribute doesn't exist yet, so no only is it created,
		// it's created as a List with the first 6 tracks
		h.UpdateItem(
			albums,
			radioHead,
			"SET Tracks = :tx1_6",
			nil,
			dt.M(":tx1_6", dt.L(
				dt.S(okComputerTracks[0]),
				dt.S(okComputerTracks[1]),
				dt.S(okComputerTracks[2]),
				dt.S(okComputerTracks[3]),
				dt.S(okComputerTracks[4]),
				dt.S(okComputerTracks[5]),
			)),
		)
		h.AssertTables(albums, w.ddbRows, w.sqlRows)

		// Add more tracks to an existing list
		allTracks := test.List(okComputerTracks)
		radioHead.Item["Tracks"] = ddb.Value{ddb.L, allTracks}
		w.Update(radioHead)

		h.UpdateItem(
			albums,
			radioHead,
			"SET Tracks=list_append(Tracks,:tx7_12)",
			nil,
			dt.M(":tx7_12", dt.L(
				dt.S(okComputerTracks[6]),
				dt.S(okComputerTracks[7]),
				dt.S(okComputerTracks[8]),
				dt.S(okComputerTracks[9]),
				dt.S(okComputerTracks[10]),
				dt.S(okComputerTracks[11]),
			)),
		)
		h.AssertTables(albums, w.ddbRows, w.sqlRows)

		// ---------------------------------------------------------------0--

		newRow := test.Row{
			Pk: "a",
			Sk: "b",
			Item: ddb.Item{
				"Artist": ddb.Value{ddb.S, "a"},
				"Title":  ddb.Value{ddb.S, "b"},
				"ls": ddb.Value{ddb.L, []ddb.Value{
					{ddb.N, "1"}, {ddb.N, "2"}, {ddb.N, "3"},
				}},
				"xl": ddb.Value{ddb.L, []ddb.Value{
					{ddb.N, "100"},
				}},
			},
		}
		h.PutItem(albums, newRow)
		h.UpdateItem(
			albums,
			newRow,
			"SET ls = list_append(if_not_exists(ls, :v), :v)",
			nil,
			dt.M(":v", dt.L(dt.N("8"))),
		)
		h.GetItem(albums, newRow)
		newRow.Item["ls"] = ddb.Value{ddb.L, []ddb.Value{
			{ddb.N, "1"}, {ddb.N, "2"}, {ddb.N, "3"}, {ddb.N, "8"},
		}}
		h.AssertResult(albums, newRow)

		// Init new list with existing list then append to it
		h.UpdateItem(
			albums,
			newRow,
			"SET l3 = list_append(if_not_exists(l3, ls), :v)",
			nil,
			dt.M(":v", dt.L(dt.N("9"))),
		)
		h.GetItem(albums, newRow)
		newRow.Item["l3"] = ddb.Value{ddb.L, []ddb.Value{
			{ddb.N, "1"}, {ddb.N, "2"}, {ddb.N, "3"}, {ddb.N, "8"}, {ddb.N, "9"},
		}}
		h.AssertResult(albums, newRow)

		// --

		h.UpdateItem(
			albums,
			newRow,
			"SET ls = list_append(if_not_exists(l3, ls), if_not_exists(l4, xl))",
			nil,
			nil,
		)
		h.GetItem(albums, newRow)
		newRow.Item["ls"] = ddb.Value{ddb.L, []ddb.Value{
			{ddb.N, "1"},
			{ddb.N, "2"},
			{ddb.N, "3"},
			{ddb.N, "8"},
			{ddb.N, "9"},
			{ddb.N, "100"},
		}}
		h.AssertResult(albums, newRow)
	}
}

func (s Suite) UpdateItem_List_Remove(h *test.Harness) (string, test.F) {
	return test.Name(), func(t *testing.T) {
		ds := dataset.ListChallenge2
		writeDDB, writeSQL := W(h.Mode)
		h.Load(ds, writeDDB, writeSQL)
		table := ds.TableName
		w := NewWrites(ds, h.Mode, true) // writes based on mode

		// Since DDB access OLD item values on update, this affects the result
		// of deleting multiple index values. When correct, the result is like
		// below: elements 0, 9, and 20 disappear--no  a, j, or u in result.
		// But when it's wrong and the new item/list is modified in-place,
		// removing 0 shifts everything down so that removing 9 removes k
		// instead of j.
		letters := ds.Rows[0].Clone()
		remaining := ddb.Value{ddb.L, []ddb.Value{
			// {ddb.S, "a"}, // 0
			{ddb.S, "b"}, // 1
			{ddb.S, "c"}, // 2
			{ddb.S, "d"}, // 3
			{ddb.S, "e"}, // 4
			{ddb.S, "f"}, // 5
			{ddb.S, "g"}, // 6
			{ddb.S, "h"}, // 7
			{ddb.S, "i"}, // 8
			// {ddb.S, "j"}, // 9
			{ddb.S, "k"}, // 10
			{ddb.S, "l"}, // 11
			{ddb.S, "m"}, // 12
			{ddb.S, "n"}, // 13
			{ddb.S, "o"}, // 14
			{ddb.S, "p"}, // 15
			{ddb.S, "q"}, // 16
			{ddb.S, "r"}, // 17
			{ddb.S, "s"}, // 18
			{ddb.S, "t"}, // 19
			// {ddb.S, "u"}, // 20
			{ddb.S, "v"}, // 21
			{ddb.S, "w"}, // 22
			{ddb.S, "x"}, // 23
			{ddb.S, "y"}, // 24
			{ddb.S, "z"}, // 25
		}}
		letters.Item["letters"] = remaining
		w.Update(letters)
		h.UpdateItem(
			table, ds.Rows[0],
			"REMOVE letters[20], letters[0], letters[9]",
			nil, nil,
		)
		h.AssertTables(table, w.ddbRows, w.sqlRows)
	}
}

func (s Suite) UpdateItem_CondFail(h *test.Harness) (string, test.F) {
	return test.Name(), func(t *testing.T) {
		writeDDB, writeSQL := W(h.Mode)
		h.Load(dataset.Albums1, writeDDB, writeSQL)
		ds := dataset.Albums1
		albums := ds.TableName
		radioHead := ds.Rows[1]
		w := NewWrites(ds, h.Mode, true) // writes based on mode

		// All these conditions FAIL, so the table(s) shouldn't be changed.
		// These are more complex and/or subtle conditions than other tests
		// to ensure correct logic when an item should _not_ match.
		fail := []string{
			"#y > :v2",
			"#y < :v2 AND attribute_not_exists(Title)",
			"attribute_not_exists(#y)",
			"attribute_not_exists(Artist)",
			"attribute_not_exists(Artist) OR #y > :v2",
		}
		for _, cond := range fail {
			// DDB returns a ValidationException if there's an unused value,
			// so include :v2 only if used
			m := dt.M(
				":v1", dt.N("1"), // 1999 -> 1 (but doesn't happen)
				":v2", dt.N("2000"),
			)
			if !strings.Contains(cond, ":v2") {
				m = dt.M(
					":v1", dt.N("1"), // 1999 -> 1 (but doesn't happen)
				)
			}
			h.ReturnsError(h.ClientConditionFails)
			h.UpdateItem(
				albums,
				radioHead,
				"SET #y = :v1",
				test.Alias("#y", "Year"),
				m,
				test.WithCondition(cond), // fails
			)
			h.AssertTables(albums, w.ddbRows, w.sqlRows)
		}
	}
}

func (s Suite) UpdateItem_ReturnValues(h *test.Harness) (string, test.F) {
	return test.Name(), func(t *testing.T) {
		writeDDB, writeSQL := W(h.Mode)
		h.Load(dataset.Albums1, writeDDB, writeSQL)
		ds := dataset.Albums1
		albums := ds.TableName
		radioHead := ds.Rows[1].Clone()
		w := NewWrites(ds, h.Mode, true) // writes based on mode

		// ALL_NEW -- row exists (no upsert)
		radioHead.Item["Year"] = ddb.Value{ddb.N, "0"}
		w.Update(radioHead)
		h.UpdateItem(
			albums,
			radioHead,
			"SET #y = :v",
			test.Alias("#y", "Year"),
			dt.M(":v", dt.N("0")),
			test.WithReturnValues(ddb.ALL_NEW, false), // <--
		)
		h.AssertResult(albums, radioHead) // <--
		h.AssertTables(albums, w.ddbRows, w.sqlRows)

		// ALL_NEW -- row does not exists (upsert)
		tina84 := test.GetRow(dataset.Tina80s, "Year", "1984").Clone()
		// Since the row doesn't exist, the upsert doesn't have Year,
		// but it will have Label because update is applied after upsert.
		delete(tina84.Item, "Year")
		tina84.Item["Label"] = ddb.Value{ddb.S, "Capitol"}
		w.Insert(tina84)
		h.UpdateItem(
			albums,
			tina84, // key
			"SET Label = :v",
			nil,
			dt.M(":v", dt.S("Capitol")),
			test.WithReturnValues(ddb.ALL_NEW, false), // <--
		)
		h.AssertResult(albums, tina84) // <--
		h.AssertTables(albums, w.ddbRows, w.sqlRows)

		// UPDATED_NEW -- row exists ^
		tina84.Item["Tracks"] = ddb.Value{ddb.N, "9"}
		delete(tina84.Item, "Label")
		w.Update(tina84)
		h.UpdateItem(
			albums,
			tina84, // key
			"SET Tracks = :n REMOVE Label",
			nil,
			dt.M(":n", dt.N("9")),
			test.WithReturnValues(ddb.UPDATED_NEW, false), // <--
		)
		// Cannot h.AssertResult(albums, tina84) because return is a partial
		// item with no pk or sk, so AssertResult would panic. This output is
		// correct:
		//   aws dynamodb update-item --profile local --table-name Albums_1 \
		//   --key '{"Artist": {"S": "Radio Head"}, \
		//   "Title":{"S":"OK Computer"} }' --update-expression \
		//   'REMOVE Tracks' --return-values UPDATED_OLD
		//   {
		//       "Attributes": {
		//           "Tracks": {
		//               "N": "12"
		//           }
		//       }
		//   }
		h.Equal(
			h.Result(albums),
			[]ddb.Item{{"Tracks": ddb.Value{ddb.N, "9"}}}, // <--
		)
		h.AssertTables(albums, w.ddbRows, w.sqlRows)

		// UPDATED_OLD -- row exists ^
		delete(tina84.Item, "Tracks")
		w.Update(tina84)
		h.UpdateItem(
			albums,
			tina84, // key
			"REMOVE Tracks",
			nil,
			nil,
			test.WithReturnValues(ddb.UPDATED_OLD, false), // <--
		)
		h.Equal(
			h.Result(albums),
			[]ddb.Item{{"Tracks": ddb.Value{ddb.N, "9"}}}, // <--
		)
		h.AssertTables(albums, w.ddbRows, w.sqlRows)

		// UPDATED_OLD with condition and row exists

		// Use radioHead because tina84 has no more attributes, just pk.
		// Near top of this subtest, radioHead2.Year was set to 0.
		delete(radioHead.Item, "Year")
		w.Update(radioHead)
		h.UpdateItem(
			albums,
			radioHead,
			"REMOVE #y",
			test.Alias("#y", "Year"),
			nil,
			test.WithReturnValues(ddb.UPDATED_OLD, false),
			test.WithCondition("attribute_exists(#y)"),
		)
		h.Equal(
			h.Result(albums),
			[]ddb.Item{{"Year": ddb.Value{ddb.N, "0"}}},
		)
		h.AssertTables(albums, w.ddbRows, w.sqlRows)
	}
}

func (s Suite) UpdateItem_ADD(h *test.Harness) (string, test.F) {
	return test.Name(), func(t *testing.T) {
		writeDDB, writeSQL := W(h.Mode)
		h.Load(dataset.Albums1, writeDDB, writeSQL)
		ds := dataset.Albums1
		albums := ds.TableName
		radioHead := ds.Rows[1].Clone()
		w := NewWrites(ds, h.Mode, true) // writes based on mode

		// ------------------------------------------------------------------
		// Number

		// Tracks doesn't exist, so it should be created and +=12
		radioHead.Item["Tracks"] = ddb.Value{ddb.N, "12"}
		w.Update(radioHead)
		h.UpdateItem(
			albums,
			radioHead,
			"ADD Tracks :n",
			nil,
			dt.M(":n", dt.N("12")),
			test.WithCondition("attribute_exists(Artist)"),
		)
		h.AssertResult(albums)
		h.AssertTables(albums, w.ddbRows, w.sqlRows)

		// Run again and since Tracks exists it becomes 12+12=24
		// so 12+12=24
		radioHead.Item["Tracks"] = ddb.Value{ddb.N, "24"}
		w.Update(radioHead)
		w.Update(radioHead)
		h.UpdateItem(
			albums,
			radioHead,
			"ADD Tracks :n",
			nil,
			dt.M(":n", dt.N("12")),
			test.WithCondition("attribute_exists(Artist)"),
		)
		h.AssertResult(albums)
		h.AssertTables(albums, w.ddbRows, w.sqlRows)

		// ------------------------------------------------------------------
		// string set (SS)

		// TrackList doesn't exist, so this creates the set with 1 value
		// (DDB doesn't allow empty sets). Note: ddb.NewSet is required here
		// because internally mlrd sets are maps to ensure unique values and
		// because MySQL doesn't have JSON set functions.
		radioHead.Item["TrackList"] = ddb.Value{ddb.SS, ddb.NewSet("Airbag")}
		w.Update(radioHead)
		h.UpdateItem(
			albums,
			radioHead,
			"ADD TrackList :t",
			nil,
			dt.M(":t", dt.SS("Airbag")),
			test.WithCondition("attribute_exists(Artist)"),
		)
		h.AssertResult(albums)
		h.AssertTables(albums, w.ddbRows, w.sqlRows)

		// Sets don't allow duplicate values, so add value again but set
		// doesn't change
		h.UpdateItem(
			albums,
			radioHead,
			"ADD TrackList :t",
			nil,
			dt.M(":t", dt.SS("Airbag")),
			test.WithCondition("attribute_exists(Artist)"),
		)
		h.AssertResult(albums)
		h.AssertTables(albums, w.ddbRows, w.sqlRows)
	}
}

func (s Suite) UpdateItem_DELETE(h *test.Harness) (string, test.F) {
	return test.Name(), func(t *testing.T) {
		writeDDB, writeSQL := W(h.Mode)
		h.Load(dataset.Sets1, writeDDB, writeSQL)
		ds := dataset.Sets1
		sets := ds.TableName
		set1 := test.GetRow(dataset.Sets1, "Id", "sets1").Clone()

		w := NewWrites(ds, h.Mode, true) // writes based on mode

		// Original ns1 value:
		//   "ns1": {ddb.NS, ddb.NewSet("0", "1", "2", "3")},
		// So this test removes (2), leaving (0,1,3).
		set1.Item["ns1"] = ddb.Value{ddb.NS, ddb.NewSet("0", "1", "3")}
		w.Update(set1)
		h.UpdateItem(
			sets,
			set1,
			"DELETE ns1 :n",
			nil,
			dt.M(":n", dt.NS("2")),
		)
		h.AssertResult(sets)
		h.AssertTables(sets, w.ddbRows, w.sqlRows)

		// Double delete on two different types of sets. Original ss1:
		//   "ss1": {ddb.SS, ddb.NewSet("a", "b", "c", "d")},
		set1.Item["ns1"] = ddb.Value{ddb.NS, ddb.NewSet("1", "3")}
		set1.Item["ss1"] = ddb.Value{ddb.SS, ddb.NewSet("c", "d")}
		w.Update(set1)
		h.UpdateItem(
			sets,
			set1,
			"DELETE ss1 :s, ns1 :n",
			nil,
			dt.M(
				":s", dt.SS("a", "b"),
				":n", dt.NS("0"),
			),
		)
		h.AssertResult(sets)
		h.AssertTables(sets, w.ddbRows, w.sqlRows)

		// Remove all items from ss1 and the set attribute should be removed
		delete(set1.Item, "ss1")
		w.Update(set1)
		h.UpdateItem(
			sets,
			set1,
			"DELETE ss1 :s",
			nil,
			dt.M(":s", dt.SS("c", "d")),
		)
		h.AssertResult(sets)
		h.AssertTables(sets, w.ddbRows, w.sqlRows)

		// Remove a set value that doesn't exist: no error, no change to set.
		// ns1 = (1,3) so removing 0 should be a no-op.
		h.UpdateItem(
			sets,
			set1,
			"DELETE  ns1 :n",
			nil,
			dt.M(":n", dt.NS("0")),
		)
		h.AssertResult(sets)
		h.AssertTables(sets, w.ddbRows, w.sqlRows)
	}
}

func (s Suite) UpdateItem_Original_Values(h *test.Harness) (string, test.F) {
	return test.Name(), func(t *testing.T) {
		ds := dataset.EmptyPk
		table := ds.TableName
		writeDDB, writeSQL := W(h.Mode)
		h.Load(ds, writeDDB, writeSQL)
		w := NewWrites(ds, h.Mode, false) // writes based on mode

		h.AssertTables(
			table,
			test.EmptyTable, // DDB
			test.EmptyTable, // SQL
		)

		itemBefore := ddb.Item{
			"Id": ddb.Value{ddb.S, "1"},
			"a":  ddb.Value{ddb.S, "1"},
			"b":  ddb.Value{ddb.S, "2"},
			"c":  ddb.Value{ddb.S, "3"},
		}
		rowBefore := test.Row{Pk: "1", Item: itemBefore}

		w.Insert(rowBefore)
		h.PutItem(table, rowBefore)
		h.AssertResult(table)
		h.AssertTables(table, w.ddbRows, w.sqlRows)

		h.UpdateItem(
			table,
			rowBefore, // <-- ORIGINAL ROW
			"REMOVE a SET b = a, c = b",
			nil,
			nil,
		)

		// After update, row should be:
		itemAfter := ddb.Item{
			"Id": ddb.Value{ddb.S, "1"},
			"b":  ddb.Value{ddb.S, "1"},
			"c":  ddb.Value{ddb.S, "2"},
		}
		rowAfter := test.Row{Pk: "1", Item: itemAfter}
		h.AssertResult(table)
		w.Update(rowAfter)
		h.AssertTables(table, w.ddbRows, w.sqlRows)
	}
}
