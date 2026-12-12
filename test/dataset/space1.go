// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package dataset

import (
	"github.com/mlrd-tech/mlrd/ddb"
	"github.com/mlrd-tech/mlrd/test"
)

var Space1 = test.Dataset{
	TableName: "space",
	Config:    test.File("config/space1.yaml"),
	PkAttrib:  "id",
	PkCode:    ddb.N,
	Rows: []test.Row{
		{"1", "", ddb.Item{"id": {ddb.N, "1"}, "a z": {ddb.S, "r0"}, "a": {ddb.S, "a0"}, "b ": {ddb.S, " B 0 "}}},
		{"2", "", ddb.Item{"id": {ddb.N, "2"}, "a z": {ddb.S, "r1"}, "a": {ddb.S, "a1"}, "b ": {ddb.S, " B 1 "}}},
		{"3", "", ddb.Item{"id": {ddb.N, "3"}, "a z": {ddb.S, "r2"}, "a": {ddb.S, "a2"}, "b ": {ddb.S, " B 2 "}}},
	},
}
