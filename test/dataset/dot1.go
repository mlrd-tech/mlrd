// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package dataset

import (
	"github.com/mlrd-tech/mlrd/ddb"
	"github.com/mlrd-tech/mlrd/test"
)

var Dot1 = test.Dataset{
	TableName: "dot",
	Config:    test.File("config/dot1.yaml"),
	PkAttrib:  "id",
	SkAttrib:  "",
	Rows: []test.Row{
		{"1", "", ddb.Item{
			"id":  {ddb.N, "1"},
			"a.b": {ddb.S, "key1"},
			"a": {ddb.M, ddb.Item{
				"b": {ddb.S, "b"},
			}},
		}},
		{"2", "", ddb.Item{
			"id":  {ddb.N, "2"},
			"a.b": {ddb.S, "key2"},
			"a": {ddb.M, ddb.Item{
				"b": {ddb.S, "b"},
			}},
		}},
	},
}
