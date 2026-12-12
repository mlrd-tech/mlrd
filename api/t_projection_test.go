// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"testing"

	"github.com/mlrd-tech/dt"
	"github.com/mlrd-tech/mlrd/config"
	"github.com/mlrd-tech/mlrd/test"
	"github.com/mlrd-tech/mlrd/test/dataset"
)

func (s Suite) Projection(h *test.Harness) (string, test.F) {
	readSQL := h.Mode >= config.MODE_3_PRE_SQL
	readDDB := !readSQL
	return test.Name(), func(*testing.T) {
		h.Load(dataset.Madonna80s, readDDB, readSQL)
		albums := dataset.Madonna80s.TableName
		madonna80s := dataset.Madonna80s.Rows
		madonna83 := test.GetRow(dataset.Madonna80s, "Year", "1983")

		// Year only items
		madonnaYears := make([]test.Row, len(madonna80s))
		for i, row := range madonna80s {
			madonnaYears[i] = row.Only("Year", "Year", "Year")
		}

		h.GetItem(
			albums,
			madonna83,
			test.WithNames(test.Alias("#y", "Year")),
			test.WithProjection("#y"),
		)
		h.AssertResult(albums, madonna83.Only("Year", "Year", "Year"))

		h.BatchGet(
			albums,
			madonna80s,
			test.WithNames(test.Alias("#y", "Year")),
			test.WithProjection("#y"),
		)
		h.AssertResult(albums, madonnaYears...)

		h.Query(
			albums,
			"Artist = :a",
			test.WithNames(test.Alias("#y", "Year")),
			test.WithValues(dt.M(":a", dt.S("Madonna"))),
			test.WithProjection("#y"),
		)
		h.AssertResult(albums, madonnaYears...)

		h.Scan(
			albums,
			test.WithNames(test.Alias("#y", "Year")),
			test.WithProjection("#y"),
		)
		h.AssertResult(albums, madonnaYears...)
	}
}
