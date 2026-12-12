// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package dataset

import (
	"github.com/mlrd-tech/mlrd/ddb"
	"github.com/mlrd-tech/mlrd/test"
)

var ListChallenge2 = test.Dataset{
	TableName: "GenericPk",
	Config:    test.File("config/generic-pk.yaml"),
	PkAttrib:  "Id",
	SkAttrib:  "",
	Rows: []test.Row{
		{
			"a-z", "",
			ddb.Item{
				"Id": {ddb.S, "a-z"},
				"letters": {
					ddb.L, []ddb.Value{
						{ddb.S, "a"}, // 0
						{ddb.S, "b"}, // 1
						{ddb.S, "c"}, // 2
						{ddb.S, "d"}, // 3
						{ddb.S, "e"}, // 4
						{ddb.S, "f"}, // 5
						{ddb.S, "g"}, // 6
						{ddb.S, "h"}, // 7
						{ddb.S, "i"}, // 8
						{ddb.S, "j"}, // 9
						{ddb.S, "k"}, // 10
						{ddb.S, "l"}, // 11
						{ddb.S, "m"}, // 12
						{ddb.S, "n"}, // 13
						{ddb.S, "o"}, // 14
						{ddb.S, "p"}, // 15
						{ddb.S, "q"}, // 16
						{ddb.S, "r"}, // 17
						{ddb.S, "s"}, // 18
						{ddb.S, "t"}, // 19
						{ddb.S, "u"}, // 20
						{ddb.S, "v"}, // 21
						{ddb.S, "w"}, // 22
						{ddb.S, "x"}, // 23
						{ddb.S, "y"}, // 24
						{ddb.S, "z"}, // 25
					},
				},
			},
		},
	},
}
