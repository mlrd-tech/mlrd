// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"slices"
	"testing"

	"github.com/mlrd-tech/dt"

	"github.com/mlrd-tech/mlrd/config"
	"github.com/mlrd-tech/mlrd/ddb"
	"github.com/mlrd-tech/mlrd/test"
	"github.com/mlrd-tech/mlrd/test/dataset"
)

func (s Suite) Scan(h *test.Harness) (string, test.F) {
	readSQL := h.Mode >= config.MODE_3_PRE_SQL
	readDDB := !readSQL
	return test.Name(), func(*testing.T) {
		h.Load(dataset.Albums1, readDDB, readSQL)
		albums := dataset.Albums1.TableName
		allAlbums := dataset.Albums1.Rows

		// A simple scan, no options, just all the rows
		h.Scan(albums)
		h.AssertResult(albums, allAlbums...)

		// Scan COUNT(*), no actual rows
		allAlbumTitles := make([]test.Row, len(dataset.Albums1.Rows))
		for i, row := range allAlbums {
			allAlbumTitles[i] = row.Only("Title", "Title", "Title")
		}

		h.Scan(albums, test.WithSelect(ddb.SELECT_COUNT))
		h.AssertResult(albums) // no items because ^
		h.AssertScan(albums, nil, 3, 3)

		// lastKey := test.GetRow(dataset.Albums1, "Artist", "Taylor Dayne")

		// Scan with projection
		h.Scan(albums, test.WithProjection("Title"))
		h.AssertResult(albums, allAlbumTitles...)

		// Scan adds pk and sk to any projection to determine LastEvaluatedKey,
		// then removes the added pk/sk to restore the original projection.
		// So test here is: if original projection is pk/sk, then they're NOT
		// removed.
		titles := make([]test.Row, len(allAlbums))
		for i, row := range allAlbums {
			titles[i] = row.Only("Artist", "Title", "Title", "Artist")
		}
		h.Scan(albums, test.WithProjection("Title, Artist"))
		h.AssertResult(albums, titles...)
	}
}

func (s Suite) Query(h *test.Harness) (string, test.F) {
	readSQL := h.Mode >= config.MODE_3_PRE_SQL
	readDDB := !readSQL
	return test.Name(), func(*testing.T) {
		albums := dataset.Tina80s.TableName
		tina80s := dataset.Tina80s
		h.Load(tina80s, readDDB, readSQL)

		// Simple query with just a partitionKey=? key condition, match all rows
		h.Query(
			albums,
			"Artist=:a", // key cond
			test.WithValues(dt.M(":a", dt.S("Tina Turner"))),
		)
		h.AssertResult(albums, tina80s.Rows...)

		// Filter condition removes "Private Dancer" (1984) and "Break Every
		// Rule" (1986), leaving only "Foreign Affair" (1989)
		tina89 := test.GetRow(tina80s, "Year", "1989")
		h.Query(
			albums,
			"Artist=:a", // key cond
			test.WithFilter("#y > :y"),
			test.WithNames(map[string]string{"#y": "Year"}),
			test.WithValues(dt.M(
				":a", dt.S("Tina Turner"),
				":y", dt.N(1986),
			)),
		)
		h.AssertResult(albums, tina89)

		// Similar to above but query secondary index
		h.Query(
			albums,
			"#y = :y", // key cond
			test.WithIndex("Year"),
			test.WithNames(map[string]string{"#y": "Year"}),
			test.WithValues(dt.M(
				":y", dt.N(1989),
			)),
		)
		h.AssertResult(albums, tina89)
	}
}

func (s Suite) IndexProjection(h *test.Harness) (string, test.F) {
	readSQL := h.Mode >= config.MODE_3_PRE_SQL
	readDDB := !readSQL
	return test.Name(), func(*testing.T) {
		ds := dataset.IndexProject
		h.Load(ds, readDDB, readSQL)
		table := ds.TableName

		h.Scan(table)
		h.AssertResult(table, ds.Rows...)

		h.Scan(
			table,
			test.WithSelect(ddb.SELECT_PROJECTED_ATTRIBUTES),
			test.WithIndex("all"),
		)
		h.AssertResult(table, ds.Rows...)

		keys := []string{"part", "sort", "a", "b"}
		ko := ds.Clone(func(row *test.Row) bool {
			for k := range row.Item {
				if slices.Contains(keys, k) {
					continue
				}
				delete(row.Item, k) // non-key attrib
			}
			return true
		})
		h.Scan(
			table,
			test.WithSelect(ddb.SELECT_PROJECTED_ATTRIBUTES),
			test.WithIndex("keys_only"),
		)
		h.AssertResult(table, ko.Rows...)

		// Yes, ":-)" is really the attribute name
		keys = append(keys, ":-)")
		inc := ds.Clone(func(row *test.Row) bool {
			delete(row.Item, "z")
			return true
		})
		h.Scan(
			table,
			test.WithSelect(ddb.SELECT_PROJECTED_ATTRIBUTES),
			test.WithIndex("included"),
		)
		h.AssertResult(table, inc.Rows...)
	}
}
