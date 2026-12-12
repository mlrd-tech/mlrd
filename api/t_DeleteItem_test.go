// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"testing"

	"github.com/mlrd-tech/dt"
	"github.com/mlrd-tech/mlrd/config"
	"github.com/mlrd-tech/mlrd/ddb"
	"github.com/mlrd-tech/mlrd/test"
	"github.com/mlrd-tech/mlrd/test/dataset"
)

func (s Suite) DeleteItem(h *test.Harness) (string, test.F) {
	writeDDB := h.Mode <= config.MODE_1_BACKFILL
	writeSQL := h.Mode >= config.MODE_4_SQL
	if !writeDDB && !writeSQL {
		panic("sym_DeleteOne mode not 1, 2, or 5")
	}
	return test.Name(), func(*testing.T) {
		ds := dataset.Albums1
		h.Load(ds, writeDDB, writeSQL)

		albums := dataset.Albums1.TableName
		allAlbums := dataset.Albums1.Rows

		// Simple as it gets: delete one row, the rest remain.
		h.DeleteItem(albums, allAlbums[0])
		h.AssertResult(albums)
		if writeDDB {
			h.AssertTables(albums, allAlbums[1:], test.EmptyTable)
		} else {
			h.AssertTables(albums, test.EmptyTable, allAlbums[1:])
		}

		// Delete a nonexistent row, no error because no condition
		tina := dataset.Tina80s.Rows[0] // Tina80s not loaded
		h.DeleteItem(albums, tina)
		h.AssertResult(albums)
		if writeDDB {
			h.AssertTables(albums, allAlbums[1:], test.EmptyTable)
		} else {
			h.AssertTables(albums, test.EmptyTable, allAlbums[1:])
		}

		// Delete a nonexistent row, with condition, still no error because
		// the item lookup matches nothing, which makes the condition apply
		// to {}, and {} has no attribute "nop", so it passes.
		h.DeleteItem(albums, tina,
			test.WithCondition("attribute_not_exists(nop)"),
		)
		h.AssertResult(albums)
		if writeDDB {
			h.AssertTables(albums, allAlbums[1:], test.EmptyTable)
		} else {
			h.AssertTables(albums, test.EmptyTable, allAlbums[1:])
		}

		// ReturnValues ALL_OLD
		old := allAlbums[1]
		h.DeleteItem(albums, old, test.WithReturnValues(ddb.ALL_OLD, false))
		h.AssertResult(albums, old) // <-- return has item before delete
		if writeDDB {
			h.AssertTables(albums, allAlbums[2:], test.EmptyTable)
		} else {
			h.AssertTables(albums, test.EmptyTable, allAlbums[2:])
		}

		// ------------------------------------------------------------------
		// Delete with condition
		h.Load(dataset.Albums1, writeDDB, writeSQL)
		pat := test.GetRow(ds, "Artist", "Pat Benatar")

		// Delete but condition fails because year _is_ between these dates
		h.ReturnsError(h.ClientConditionFails)
		h.DeleteItem(albums, pat,
			test.WithCondition("NOT #y BETWEEN :v1 AND :v2"),
			test.WithNames(test.Alias("#y", "Year")),
			test.WithValues(dt.M(":v1", dt.N("1980"), ":v2", dt.N("1989"))),
		)

		// ReturnValuesOnConditionCheckFailure ALL_OLD
		h.ReturnsError(h.ClientConditionFailsWithItem(pat.Item))
		h.DeleteItem(albums, pat, // -- not deleted ---^
			test.WithCondition("NOT #y BETWEEN :v1 AND :v2"),
			test.WithNames(test.Alias("#y", "Year")),
			test.WithValues(dt.M(":v1", dt.N("1980"), ":v2", dt.N("1989"))),
			test.WithReturnValues(ddb.NONE, true),
		)
		h.AssertResult(albums) // no result because delete didn't happen
		if writeDDB {
			h.AssertTables(albums, allAlbums, test.EmptyTable)
		} else {
			h.AssertTables(albums, test.EmptyTable, allAlbums)
		}

		// ------------------------------------------------------------------
		// Remove "NOT" to make condition pass and delete item
		h.DeleteItem(albums, pat,
			test.WithCondition("#y BETWEEN :v1 AND :v2"),
			test.WithNames(test.Alias("#y", "Year")),
			test.WithValues(dt.M(":v1", dt.N("1980"), ":v2", dt.N("1989"))),
		)
		if writeDDB {
			h.AssertTables(albums, allAlbums[1:], test.EmptyTable)
		} else {
			h.AssertTables(albums, test.EmptyTable, allAlbums[1:])
		}

		// ------------------------------------------------------------------
		// Invalid key
		books := dataset.Books1
		book0 := books.Rows[0]
		h.ReturnsError(h.ClientError) // HTTP 400
		h.DeleteItem(albums, pat,     // not used because...
			test.WithWrongKey(books.Key(book0)), // <-- injects wrong key
		)
		if writeDDB {
			h.AssertTables(albums, allAlbums[1:], test.EmptyTable)
		} else {
			h.AssertTables(albums, test.EmptyTable, allAlbums[1:])
		}
	}
}
