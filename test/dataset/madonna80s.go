// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package dataset

import (
	"github.com/mlrd-tech/mlrd/ddb"
	"github.com/mlrd-tech/mlrd/test"
)

// https://en.wikipedia.org/wiki/Madonna_albums_discography

var Madonna80s = test.Dataset{
	TableName: "Albums",
	Config:    test.File("config/albums.yaml"),
	PkAttrib:  "Artist",
	SkAttrib:  "Title",
	AltSort:   []string{"Year"},
	Rows: []test.Row{
		{"Madonna", "Madonna", ddb.Item{"Year": {ddb.N, "1983"}, "Title": {ddb.S, "Madonna"}, "Artist": {ddb.S, "Madonna"}}},
		{"Madonna", "Like a Virgin", ddb.Item{"Year": {ddb.N, "1984"}, "Title": {ddb.S, "Like a Virgin"}, "Artist": {ddb.S, "Madonna"}}},
		{"Madonna", "True Blue", ddb.Item{"Year": {ddb.N, "1986"}, "Title": {ddb.S, "True Blue"}, "Artist": {ddb.S, "Madonna"}}},
		{"Madonna", "Like a Prayer", ddb.Item{"Year": {ddb.N, "1989"}, "Title": {ddb.S, "Like a Prayer"}, "Artist": {ddb.S, "Madonna"}}},
	},
}
