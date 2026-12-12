// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package dataset

import (
	"github.com/mlrd-tech/mlrd/ddb"
	"github.com/mlrd-tech/mlrd/test"
)

// https://en.wikipedia.org/wiki/Tina_Turner_discography

var Tina80s = test.Dataset{
	TableName: "Albums",
	Config:    test.File("config/albums.yaml"),
	PkAttrib:  "Artist",
	SkAttrib:  "Title",
	AltSort:   []string{"Year"},
	Rows: []test.Row{
		{"Tina Turner", "Private Dancer", ddb.Item{"Year": {ddb.N, "1984"}, "Title": {ddb.S, "Private Dancer"}, "Artist": {ddb.S, "Tina Turner"}}},
		{"Tina Turner", "Break Every Rule", ddb.Item{"Year": {ddb.N, "1986"}, "Title": {ddb.S, "Break Every Rule"}, "Artist": {ddb.S, "Tina Turner"}}},
		{"Tina Turner", "Foreign Affair", ddb.Item{"Year": {ddb.N, "1989"}, "Title": {ddb.S, "Foreign Affair"}, "Artist": {ddb.S, "Tina Turner"}}},
	},
}
