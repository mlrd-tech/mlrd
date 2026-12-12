// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package dataset

import (
	"github.com/mlrd-tech/mlrd/ddb"
	"github.com/mlrd-tech/mlrd/test"
)

// https://en.wikipedia.org/wiki/Pat_Benatar_discography

var PatBenatar = test.Dataset{
	TableName: "Albums",
	Config:    test.File("config/albums.yaml"),
	PkAttrib:  "Artist",
	SkAttrib:  "Title",
	AltSort:   []string{"Year"},
	Rows: []test.Row{
		{"Pat Benatar", "In the Heat of the Night", ddb.Item{"Year": {ddb.N, "1979"}, "Title": {ddb.S, "In the Heat of the Night"}, "Artist": {ddb.S, "Pat Benatar"}}},
		{"Pat Benatar", "Crimes of Passion", ddb.Item{"Year": {ddb.N, "1980"}, "Title": {ddb.S, "Crimes of Passion"}, "Artist": {ddb.S, "Pat Benatar"}}},
		{"Pat Benatar", "Precious Time", ddb.Item{"Year": {ddb.N, "1981"}, "Title": {ddb.S, "Precious Time"}, "Artist": {ddb.S, "Pat Benatar"}}},
		{"Pat Benatar", "Get Nervous", ddb.Item{"Year": {ddb.N, "1982"}, "Title": {ddb.S, "Get Nervous"}, "Artist": {ddb.S, "Pat Benatar"}}},
		{"Pat Benatar", "Tropico", ddb.Item{"Year": {ddb.N, "1984"}, "Title": {ddb.S, "Tropico"}, "Artist": {ddb.S, "Pat Benatar"}}},
		{"Pat Benatar", "Seven the Hard Way", ddb.Item{"Year": {ddb.N, "1985"}, "Title": {ddb.S, "Seven the Hard Way"}, "Artist": {ddb.S, "Pat Benatar"}}},
		{"Pat Benatar", "Wide Awake in Dreamland", ddb.Item{"Year": {ddb.N, "1988"}, "Title": {ddb.S, "Wide Awake in Dreamland"}, "Artist": {ddb.S, "Pat Benatar"}}},
		{"Pat Benatar", "True Love", ddb.Item{"Year": {ddb.N, "1991"}, "Title": {ddb.S, "True Love"}, "Artist": {ddb.S, "Pat Benatar"}}},
		{"Pat Benatar", "Gravity's Rainbow", ddb.Item{"Year": {ddb.N, "1993"}, "Title": {ddb.S, "Gravity's Rainbow"}, "Artist": {ddb.S, "Pat Benatar"}}},
		{"Pat Benatar", "Innamorata", ddb.Item{"Year": {ddb.N, "1997"}, "Title": {ddb.S, "Innamorata"}, "Artist": {ddb.S, "Pat Benatar"}}},
		{"Pat Benatar", "Go", ddb.Item{"Year": {ddb.N, "2003"}, "Title": {ddb.S, "Go"}, "Artist": {ddb.S, "Pat Benatar"}}},
	},
}
