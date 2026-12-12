// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package dataset

import (
	"github.com/mlrd-tech/mlrd/ddb"
	"github.com/mlrd-tech/mlrd/test"
)

// @AI

// PaginateSk and PaginateNoSk test index walking (pagination) for all four
// combinations of primary key and secondary index with/without a sort key.
// Both tables have the same two GSIs: gsk (g, n) and gnosk (g). Index values
// have many ties (same g, same n) so the walk must break ties using the
// primary key. N sort keys 1, 2, 10 sort differently as numbers vs. strings.

func paginateRow(p, s, g, n string) test.Row {
	item := ddb.Item{
		"p": {ddb.S, p},
		"g": {ddb.S, g},
		"n": {ddb.N, n},
	}
	if s != "" {
		item["s"] = ddb.Value{ddb.N, s}
	}
	return test.Row{Pk: p, Sk: s, Item: item}
}

var PaginateSk = test.Dataset{
	TableName: "paginate_sk",
	Config:    test.File("config/paginate-sk.yaml"),
	PkAttrib:  "p",
	PkCode:    ddb.S,
	SkAttrib:  "s",
	SkCode:    ddb.N,
	Rows: []test.Row{
		paginateRow("a", "1", "x", "2"),
		paginateRow("a", "2", "y", "10"),
		paginateRow("a", "10", "x", "2"),
		paginateRow("b", "1", "x", "10"),
		paginateRow("b", "2", "x", "2"),
		paginateRow("b", "10", "y", "2"),
		paginateRow("c", "1", "y", "2"),
		paginateRow("c", "2", "x", "2"),
		paginateRow("c", "10", "x", "10"),
	},
}

var PaginateNoSk = test.Dataset{
	TableName: "paginate_nosk",
	Config:    test.File("config/paginate-nosk.yaml"),
	PkAttrib:  "p",
	PkCode:    ddb.S,
	Rows: []test.Row{
		paginateRow("p00", "", "x", "2"),
		paginateRow("p01", "", "y", "10"),
		paginateRow("p02", "", "x", "2"),
		paginateRow("p03", "", "y", "2"),
		paginateRow("p04", "", "x", "10"),
		paginateRow("p05", "", "y", "2"),
		paginateRow("p06", "", "x", "2"),
		paginateRow("p07", "", "y", "10"),
		paginateRow("p08", "", "x", "2"),
		paginateRow("p09", "", "y", "2"),
	},
}
