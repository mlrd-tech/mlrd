// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package dataset

import (
	"github.com/mlrd-tech/mlrd/ddb"
	"github.com/mlrd-tech/mlrd/test"
)

var DeepPath1 = test.Dataset{
	TableName: "GenericPk",
	Config:    test.File("config/generic-pk.yaml"),
	PkAttrib:  "Id",
	SkAttrib:  "",
	Rows: []test.Row{
		{
			"p1",
			"",
			ddb.Item{
				"Id": {ddb.S, "p1"},
				"m1": {
					ddb.M, ddb.Item{
						"m2": {
							ddb.M, ddb.Item{
								"m3": {ddb.S, "bottom1"},
							},
						},
					},
				},
				"l1": {
					ddb.L, []ddb.Value{
						{
							ddb.L, []ddb.Value{
								{
									ddb.L, []ddb.Value{
										{ddb.S, "bottom2"},
									},
								},
							},
						},
					},
				},
				"ml1": {
					ddb.M, ddb.Item{
						"ml2": {
							ddb.L, []ddb.Value{
								{ddb.S, "bottom3"},
								{ddb.M, ddb.Item{"ml3": {ddb.L, []ddb.Value{
									{ddb.S, "bottom4"},
									{ddb.M, ddb.Item{"ml4": {ddb.S, "bottom5"}}},
								}}}},
							},
						},
					},
				},
			},
		},
	},
}
