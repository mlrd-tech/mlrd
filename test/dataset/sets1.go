// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package dataset

import (
	"github.com/mlrd-tech/mlrd/ddb"
	"github.com/mlrd-tech/mlrd/test"
)

var Sets1 = test.Dataset{
	TableName: "GenericPk",
	Config:    test.File("config/generic-pk.yaml"),
	PkAttrib:  "Id",
	SkAttrib:  "",
	Rows: []test.Row{
		{
			"sets1",
			"",
			ddb.Item{
				"Id":  {ddb.S, "sets1"},
				"ss1": {ddb.SS, ddb.NewSet("a", "b", "c", "d")},
				"ns1": {ddb.NS, ddb.NewSet("0", "1", "2", "3")},
				"bs1": {ddb.BS, ddb.NewSet(
					"Zm9v",             // foo
					"aGVsbG8gd29ybGQ=", // hello world
					"dGVzdA==",         // test
				)},
				"ss2": {ddb.SS, ddb.NewSet("z")},
			},
		},
	},
}
