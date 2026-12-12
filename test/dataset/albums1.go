// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package dataset

import (
	"github.com/mlrd-tech/mlrd/ddb"
	"github.com/mlrd-tech/mlrd/test"
)

var Albums1 = test.Dataset{
	TableName: "Albums",
	Config:    test.File("config/albums.yaml"),
	PkAttrib:  "Artist",
	SkAttrib:  "Title",
	AltSort:   []string{"Year", "Title"},
	Rows: []test.Row{
		{"Pat Benatar", "Precious Time", ddb.Item{"Year": {ddb.N, "1981"}, "Title": {ddb.S, "Precious Time"}, "Artist": {ddb.S, "Pat Benatar"}}},
		{"Radio Head", "OK Computer", ddb.Item{"Year": {ddb.N, "1999"}, "Title": {ddb.S, "OK Computer"}, "Artist": {ddb.S, "Radio Head"}}},
		{"Taylor Dayne", "Tell It to My Heart", ddb.Item{"Year": {ddb.N, "1987"}, "Title": {ddb.S, "Tell It to My Heart"}, "Artist": {ddb.S, "Taylor Dayne"}}},
	},
}
