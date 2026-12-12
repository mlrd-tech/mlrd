// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package dataset

import (
	"github.com/mlrd-tech/mlrd/ddb"
	"github.com/mlrd-tech/mlrd/test"
)

var IndexProject = test.Dataset{
	TableName: "idxProject",
	Config:    test.File("config/index-project.yaml"),
	PkAttrib:  "part",
	SkAttrib:  "sort",
	SkCode:    ddb.N,
	Rows: []test.Row{
		{"a", "1", ddb.Item{"part": {ddb.S, "a"}, "sort": {ddb.N, "1"}, "a": {ddb.S, "Q"}, "b": {ddb.S, "R"}, ":-)": {ddb.S, "heh"}, "z": {ddb.S, "z"}}},
		{"b", "1", ddb.Item{"part": {ddb.S, "b"}, "sort": {ddb.N, "1"}, "a": {ddb.S, "S"}, "b": {ddb.S, "T"}, ":-)": {ddb.S, "lol"}, "z": {ddb.S, "z"}}},
		{"b", "2", ddb.Item{"part": {ddb.S, "b"}, "sort": {ddb.N, "2"}, "a": {ddb.S, "U"}, "b": {ddb.S, "V"}, ":-)": {ddb.S, "hah"}, "z": {ddb.S, "z"}}},
	},
}
