// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"slices"
	"sort"
	"testing"

	"github.com/go-test/deep"
	"github.com/mlrd-tech/dt"
	"github.com/mlrd-tech/mlrd/ddb"
	"github.com/mlrd-tech/mlrd/test"
	"github.com/mlrd-tech/mlrd/test/dataset"
)

func (s Suite) Smoke(h *test.Harness) (string, test.F) {
	return test.Name(), func(*testing.T) {
		h.Load(dataset.Albums1, false, false)
		ds := dataset.Albums1
		albums := ds.TableName
		radioHead := ds.Rows[1].Clone()   // Radio Head, OK Computer
		w := NewWrites(ds, h.Mode, false) // writes based on mode

		h.AssertTables(
			albums,
			test.EmptyTable, // DDB
			test.EmptyTable, // SQL
		)

		w.Insert(radioHead)
		h.PutItem(albums, radioHead)
		h.AssertResult(albums)
		h.AssertTables(albums, w.ddbRows, w.sqlRows)

		h.GetItem(albums, radioHead)
		h.AssertResult(albums, radioHead)

		radioHead.Item["Rank"] = ddb.Value{ddb.N, "2"}
		w.Update(radioHead)
		h.UpdateItem(
			albums,
			radioHead,
			"SET #r = :r",
			test.Alias("#r", "Rank"),
			test.Value(test.V(":r", ddb.N, "2")),
		)
		h.AssertResult(albums)
		h.AssertTables(albums, w.ddbRows, w.sqlRows)

		h.Query(
			albums,
			"Artist=:a AND Title=:t",
			test.WithValues(test.Value(
				test.V(":a", ddb.S, "Radio Head"),
				test.V(":t", ddb.S, "OK Computer"),
			)),
		)
		h.AssertResult(albums, radioHead)

		tracks1_3 := ddb.Value{ddb.SS, ddb.NewSet(
			"Airbag",
			"Paranoid Android",
			"Subterranean Homesick Alien",
		)}
		radioHead.Item["Tracks"] = tracks1_3
		w.Update(radioHead)
		h.UpdateItem(
			albums,
			radioHead,
			"ADD Tracks :t",
			nil,
			test.Value(test.V(":t", ddb.SS, tracks1_3.Data)),
		)
		h.AssertResult(albums)
		h.AssertTables(albums, w.ddbRows, w.sqlRows)

		h.Scan(
			albums,
			test.WithFilter("contains(Tracks, :a)"),
			test.WithValues(dt.M(":a", dt.S("Airbag"))),
		)
		h.AssertResult(albums, radioHead)

		h.Scan(
			albums,
			test.WithFilter("#t=:t"),
			test.WithNames(test.Alias("#t", "Tracks")),
			test.WithValues(test.Value(test.V(":t", ddb.SS, tracks1_3.Data))),
		)
		h.AssertResult(albums, radioHead)

		h.DeleteItem(albums, radioHead)
		h.AssertResult(albums)
		h.AssertTables(
			albums,
			test.EmptyTable, // DDB
			test.EmptyTable, // SQL
		)
	}
}

func (s Suite) Sets(h *test.Harness) (string, test.F) {
	// Sets are stored differently in SQL, so this test verifies that
	// all read paths call Item.ConvertSets to translate SQL sets back
	// to DDB sets, i.e. []string with no duplicate values. If a read
	// path forgets this call, there'll be a test error like:
	//    sets_suite.go:37: operation error DynamoDB: BatchGetItem,
	//    https response error StatusCode: 200, RequestID: , deserialization
	//    failed, failed to decode response body, unexpected JSON type
	//    map[Zm9v:0 aGVsbG8gd29ybGQ=:0 dGVzdA==:0]
	// That's because SQL uses a map for sets, but the read path didn't
	// call ConvertSets, so map[string]byte != []string on JSON decode.
	return test.Name(), func(*testing.T) {
		ds := dataset.Sets1
		h.Load(ds, true, true)
		sets := ds.TableName
		row := ds.Rows[0]

		h.GetItem(sets, row)
		h.AssertResult(sets, row)

		h.BatchGet(sets, []test.Row{row})
		h.AssertResult(sets, row)

		h.Scan(sets)
		h.AssertResult(sets, row)

		h.Query(sets, "Id=:v", test.WithValues(dt.M(":v", dt.S("sets1"))))
		h.AssertResult(sets, row)

		// Write paths that return an item: ReturnValuesOnConditionCheckFailure
		// (replyError) and ReturnValues (reply)
		h.ReturnsError(h.ClientConditionFailsWithItem(row.Item))
		h.PutItem(sets, row,
			test.WithCondition("attribute_not_exists(Id)"),
			test.WithReturnValues(ddb.NONE, true),
		)

		h.PutItem(sets, row, test.WithReturnValues(ddb.ALL_OLD, false))
		h.AssertResult(sets, row)

		h.DeleteItem(sets, row, test.WithReturnValues(ddb.ALL_OLD, false))
		h.AssertResult(sets, row)

		// Duplicates in sets returns 400
		h.ReturnsError(h.ClientError)
		raw := dt.M(
			"Id", dt.S("dupe"),
			"ss", dt.SS("a", "b", "a"),
		)
		h.PutItem(sets, test.Row{}, test.WithRawItem(raw))

		h.ReturnsError(h.ClientError)
		raw = dt.M(
			"Id", dt.S("dupe"),
			"ss", dt.NS("1", "1.0"),
		)
		h.PutItem(sets, test.Row{}, test.WithRawItem(raw))
	}
}

func (s Suite) Lists(h *test.Harness) (string, test.F) {
	return test.Name(), func(t *testing.T) {
		ds := dataset.ListChallenge1
		h.Load(ds, true, true)

		h.Scan(ds.TableName, test.WithProjection("tags[0]"))
		got := []string{}
		for _, item := range h.Result(ds.TableName) {
			tags := item["tags"].Data.([]ddb.Value)
			for _, v := range tags {
				got = append(got, v.Data.(string))
			}
		}
		sort.Strings(got)
		if !slices.Equal(got, []string{"a", "z"}) {
			t.Errorf("got %v, expected [a, z]", got)
		}

		// --

		h.Scan(ds.TableName, test.WithProjection("tags[0],tags[2]"))
		got = []string{}
		for _, item := range h.Result(ds.TableName) {
			tags := item["tags"].Data.([]ddb.Value)
			for _, v := range tags {
				got = append(got, v.Data.(string))
			}
		}
		sort.Strings(got)
		if !slices.Equal(got, []string{"a", "z"}) {
			t.Errorf("got %v, expected [a, z]", got)
		}

		// --

		h.Scan(ds.TableName, test.WithProjection("tags[0],tags[1]"))
		got = []string{}
		for _, item := range h.Result(ds.TableName) {
			tags := item["tags"].Data.([]ddb.Value)
			for _, v := range tags {
				got = append(got, v.Data.(string))
			}
		}
		sort.Strings(got)
		if !slices.Equal(got, []string{"a", "b", "y", "z"}) {
			t.Errorf("got %v, expected a, b, y, z]", got)
		}

		// --

		h.Scan(ds.TableName, test.WithProjection("a[0][1]"))
		gotItems := h.Result(ds.TableName)
		expectItems := []ddb.Item{{}, {}}
		if diff := deep.Equal(gotItems, expectItems); diff != nil {
			t.Error(diff)
		}
	}
}

func (s Suite) Number(h *test.Harness) (string, test.F) {
	return test.Name(), func(t *testing.T) {
		ds := dataset.Reviews1
		h.Load(ds, true, true)
		w := NewWrites(ds, h.Mode, true) // writes based on mode
		reviews := dataset.Reviews1.TableName

		// To test that the pk is stored as a real number 3, not as string "3",
		// first modify the existing id=3 in the expected write set (w)
		row3 := test.GetRow(ds, "id", "3").Clone()
		row3.Item["user"] = ddb.Value{ddb.S, "Sara"}
		delete(row3.Item, "review")
		w.Update(row3)

		// Then the real test: clone row 3 again so we don't modify the same
		// Item map, and change 3 -> 3.0e0, which is the same iff pk is a real
		// number. If not (if it's stored as a string), then "3" != "3.0e0" so
		// the PutItem adds a 4th row instead of overwriting the original row 3
		// with the changes made above.
		row3copy := row3.Clone()
		row3copy.Item["id"] = ddb.Value{ddb.N, "3.0e0"}

		h.PutItem(reviews, row3copy)
		h.AssertTables(reviews, w.ddbRows, w.sqlRows)
	}
}

func (s Suite) Bugs(h *test.Harness) (string, test.F) {
	return test.Name(), func(*testing.T) {
		h.Load(dataset.Albums1, true, true)
		ds := dataset.Albums1
		albums := ds.TableName
		taylor := ds.Rows[2]             // Taylor Dayne, Tell It to My Heart
		w := NewWrites(ds, h.Mode, true) // writes based on mode

		// This update should NOT be applied because Year=1900 is FALSE.
		// But sadly there was a bug in expr.NewConditionExpr detecting other
		// cond that made it flip true -> false after the AND instead of
		// staying true. Since the expr.Condition bools are used to determine
		// fast path (i.e. non-transaction) writes, the fast path was executed
		// without the cond expression, and update applied when it shouldn't.
		h.ReturnsError(h.ClientConditionFails)
		h.UpdateItem(
			albums,
			taylor,
			"SET #r = :r",
			test.Alias("#r", "Rank", "#y", "Year"),
			dt.M(":r", dt.N(2), ":y", dt.N(1900)),
			test.WithCondition("#y = :y AND attribute_exists(Artist)"),
		)
		h.AssertResult(albums)
		h.AssertTables(albums, w.ddbRows, w.sqlRows)

		// Second verb missed because lexer and mysql didn't agree on case. :-(
		// Even stupider: it checked the string value instead of the token
		// type--there's an expr.Verb token type, which is checks now.
		newTaylor := taylor.Clone()
		newTaylor.Item["foo"] = ddb.Value{ddb.S, "ok"}
		delete(newTaylor.Item, "Year")
		w.Update(newTaylor)
		h.UpdateItem(
			albums,
			taylor,
			"set foo=:n remove #y",
			test.Alias("#y", "Year"),
			dt.M(":n", dt.S("ok")),
		)
		h.AssertResult(albums)
		h.AssertTables(albums, w.ddbRows, w.sqlRows)

		// No update expr is allowed: it upserts the key, which is why the 2nd
		// row does not have Year. This is a valid "update" but a bad one
		// because was the user intending to update the item or insert it?
		// Can't tell.
		starshipYear := test.Row{
			Pk: "Starship",
			Sk: "Knee Deep in the Hoopla",
			Item: ddb.Item{
				"Artist": ddb.Value{ddb.S, "Starship"},
				"Title":  ddb.Value{ddb.S, "Knee Deep in the Hoopla"},
				"Year":   ddb.Value{ddb.N, "1985"},
			},
		}
		starshipKeyOnly := starshipYear.Clone()
		delete(starshipKeyOnly.Item, "Year") // Year lost on bad update
		w.Insert(starshipKeyOnly)
		h.UpdateItem(
			albums,
			starshipYear,
			"", // <- no update expr
			test.Alias(),
			dt.M(),
		)
		h.AssertTables(albums, w.ddbRows, w.sqlRows)

		// Can't have empty string key values
		invalidRow := test.Row{
			Pk: "-",
			Sk: "-",
			Item: ddb.Item{
				"Artist": ddb.Value{ddb.S, ""},
				"Title":  ddb.Value{ddb.S, ""},
				"Year":   ddb.Value{ddb.N, "1980"},
			},
		}
		h.ReturnsError(h.ClientError)
		h.PutItem(
			albums,
			invalidRow,
		)
		h.AssertResult(albums)
		h.AssertTables(albums, w.ddbRows, w.sqlRows)

		// Key value with literal {}. ddb.ValueScanner.Scan naively treated
		// b[0]=='{' as a ddb.Value. Now it uses ValueScanner.Code that's only
		// set for key col values (for which the data type is always known),
		// otherwise value really is a ddb.Value.
		curlBraces := test.Row{
			Pk: "{foo}",
			Sk: "{bar}",
			Item: ddb.Item{
				"Artist": ddb.Value{ddb.S, "{foo}"},
				"Title":  ddb.Value{ddb.S, "{bar}"},
				"Year":   ddb.Value{ddb.N, "1980"},
			},
		}
		w.Insert(curlBraces)
		h.PutItem(albums, curlBraces)
		h.AssertResult(albums)
		h.Query(
			albums,
			"Artist=:a AND Title=:t",
			test.WithValues(test.Value(
				test.V(":a", ddb.S, curlBraces.Pk),
				test.V(":t", ddb.S, curlBraces.Sk),
			)),
			test.WithProjection("Artist, Title, #y"),
			test.WithNames(test.Alias("#y", "Year")),
		)
		h.AssertResult(albums, curlBraces)

		// size(a) (N) > :v (S): should be an error, but DDB is silent and
		// matches nothing, so mlrd does too
		h.Scan(
			albums,
			test.WithFilter("size(Artist) > :s"),
			test.WithValues(dt.M(":s", dt.S("nope"))),
		)
		h.AssertResult(albums)

		// ...but size(a)=size(b) is allowed
		h.Scan(
			albums,
			test.WithFilter("size(Artist) > size(Title)"),
		)
		h.AssertResult(albums) // as it turns out, no Artist > Title

		// Case-sensitive string literals (connection collation)
		h.UpdateItem(
			albums,
			taylor,
			"SET disc = :cd",
			nil,
			dt.M(":cd", dt.S("CD")),
		)
		h.Query(
			albums,
			"Artist=:a",
			test.WithValues(test.Value(
				test.V(":a", ddb.S, "Taylor Dayne"),
				test.V(":lcCD", ddb.S, "cd"),
				test.V(":ucCD", ddb.S, "CD"),
			)),
			test.WithFilter(":lcCD=:ucCD"),
		)
		h.AssertResult(albums) // correct: "CD" != "cd"

		// Key attrib literal "a.b" but item also has map a.b. :-| Without an
		// alias "a.b" is the map; with an alias it's the key. SQL condition
		// building used to get this wrong.
		h.Load(dataset.Dot1, true, true)
		dsDot1 := dataset.Dot1
		dot := dsDot1.TableName
		h.Scan(
			dot,
			test.WithFilter("a.b = :b"),
			test.WithValues(dt.M(":b", dt.S("b"))),
		)
		h.AssertResult(dot, dsDot1.Rows...)

		// ...but literal "a.b" via alias matches nothing b/c that's the index
		h.Scan(
			dot,
			test.WithFilter("#ab = :b"),
			test.WithNames(test.Alias("#ab", "a.b")), // <--
			test.WithValues(dt.M(":b", dt.S("b"))),
		)
		h.AssertResult(dot) // no rows
		// ...but to make sure it's really index, use a matching index value
		h.Scan(
			dot,
			test.WithFilter("#ab = :k"),
			test.WithNames(test.Alias("#ab", "a.b")),
			test.WithValues(dt.M(":k", dt.S("key2"))), // <--
		)
		h.AssertResult(dot, dsDot1.Rows[1])
	}
}

func (s Suite) Binary(h *test.Harness) (string, test.F) {
	// readSQL := h.Mode >= config.MODE_3_PRE_SQL
	// readDDB := !readSQL
	return test.Name(), func(*testing.T) {
		h.Load(dataset.Devices, false, false)
		ds := dataset.Devices
		devices := ds.TableName

		// Insert a binary key item
		dev0 := ds.Row("HxKUqg==", "")
		h.PutItem(devices, dev0)

		// Scan binary item
		h.Scan(devices)
		h.AssertResult(devices, dev0)

		// Query binary item
		dev0id := dev0.Item["deviceId"].Data.([]byte)
		h.Query(
			devices,
			"deviceId=:id", // key cond
			test.WithValues(dt.M(":id", dt.B(dev0id))),
		)
		h.AssertResult(devices, dev0)

		// B key range comparison
		dev2_1 := ds.Row("FRKUAQ==", "tgGUqswAoAA=")
		dev2_2 := ds.Row("FRKUAQ==", "01y3AB8+CP4=")
		h.PutItem(devices, dev2_1)
		h.PutItem(devices, dev2_2)
		h.Query(
			devices,
			"deviceId=:id and pkt>:pkt", // key cond
			test.WithValues(dt.M(
				":id", dt.B(dev2_1.Item["deviceId"].Data.([]byte)),
				":pkt", dt.B(dev2_1.Item["pkt"].Data.([]byte)),
			)),
		)
		h.AssertResult(devices, dev2_2)

		// B should sort by byte not base64 string. dev2_1.sig = IQDE/1o=
		// which is _greater_ than this byte seq as string:
		b := []byte{0x21, 0x00, 0xc4, 0xff, 0xff} // IQDE//8=
		// Therefore, if inequality is using base64 string there'll be no
		// result (test fails). But if it uses actual bytes then result is
		// dev2.1 because its last sig byte is 0x5a which is < 0xff.
		h.Scan(
			devices,
			test.WithFilter("sig < :b"),
			test.WithValues(dt.M(":b", dt.B(b))),
		)
		h.AssertResult(devices, dev2_1)

		// begins_with with bytes (key)
		h.Scan(
			devices,
			test.WithFilter("begins_with(checksum, :eeee)"), // GSI
			test.WithValues(dt.M(":eeee", dt.B([]byte{0xee, 0xee}))),
		)
		h.AssertResult(devices, dev0)

		// begins_with with bytes (non-key)
		h.Scan(
			devices,
			test.WithFilter("begins_with(sig, :c)"), // non-key
			test.WithValues(dt.M(":c", dt.B([]byte{0x9c}))),
		)
		h.AssertResult(devices, dev0)

		// Delete binary keys
		h.DeleteItem(devices, dev2_1)
		h.DeleteItem(devices, dev2_2)
		h.Scan(devices)
		h.AssertResult(devices, dev0)

		// Get binary item
		h.GetItem(devices, dev0)
		h.AssertResult(devices, dev0)

		// Make sure that GetItem isn't false-positive: this item doesn't exist
		h.GetItem(devices, dev2_1)
		h.AssertResult(devices)
	}
}

func (s Suite) Space(h *test.Harness) (string, test.F) {
	return test.Name(), func(*testing.T) {
		ds := dataset.Space1
		space := ds.TableName
		h.Load(ds, true, true)

		// Can query index on attrib "a z"
		h.Query(
			space,
			"#a_z = :v", // key cond
			test.WithIndex("spaceA"),
			test.WithNames(test.Alias("#a_z", "a z")),
			test.WithValues(dt.M(":v", dt.S("r1"))),
		)
		h.AssertResult(space, ds.Rows[1])

		// Can filter by attrib "b "
		h.Scan(
			space,
			test.WithFilter("#b = :v"),
			test.WithNames(test.Alias("#b", "b ")),
			test.WithValues(dt.M(":v", dt.S(" B 2 "))),
		)
		h.AssertResult(space, ds.Rows[2])
	}
}
