// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package dataset

import (
	"github.com/mlrd-tech/mlrd/ddb"
	"github.com/mlrd-tech/mlrd/test"
)

var ListChallenge1 = test.Dataset{
	TableName: "GenericPk",
	Config:    test.File("config/generic-pk.yaml"),
	PkAttrib:  "Id",
	SkAttrib:  "",
	Rows: []test.Row{
		{
			"lc1", "",
			ddb.Item{
				"Id": {ddb.S, "lc1"},
				"a": {
					ddb.L, []ddb.Value{
						{ // a[0]
							ddb.M, ddb.Item{
								"b": {
									ddb.L, []ddb.Value{
										{ddb.S, "x1"},
									},
								},
							},
						},
						{ // a[1]
							ddb.M, ddb.Item{
								"b": {
									ddb.L, []ddb.Value{
										{ddb.S, "x2"},
									},
								},
							},
						},
					},
				},
				"tags": {ddb.L, []ddb.Value{{ddb.S, "a"}, {ddb.S, "b"}}},
			},
		},
		{
			"lc2", "",
			ddb.Item{
				"Id":   {ddb.S, "lc2"},
				"tags": {ddb.L, []ddb.Value{{ddb.S, "z"}, {ddb.S, "y"}}},
			},
		},
	},
}
