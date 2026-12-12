// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package dataset

import (
	"github.com/mlrd-tech/mlrd/ddb"
	"github.com/mlrd-tech/mlrd/test"
)

var DeepPath2 = test.Dataset{
	TableName: "GenericPk",
	Config:    test.File("config/generic-pk.yaml"),
	PkAttrib:  "Id",
	SkAttrib:  "",
	Rows: []test.Row{
		{
			"p2",
			"",
			ddb.Item{
				"Id":     {ddb.S, "p2"},
				"Artist": {ddb.S, "Cyndi Lauper"},
				"Title":  {ddb.S, "She's So Unusual"},
				"Year":   {ddb.N, "1983"},
				"Tracks": {
					ddb.SS, ddb.NewSet(
						"Money Changes Everything",
						"Girls Just Want To Have Fun",
						"When You Were Mine",
						"Time After Time",
					),
				},
				"Meta": {
					ddb.M, ddb.Item{
						"Label":    ddb.Value{ddb.S, "Portrait"},
						"Producer": ddb.Value{ddb.S, "Rick Chertoff"},
						"Released": ddb.Value{
							ddb.L, []ddb.Value{
								{
									ddb.M, ddb.Item{
										"US": ddb.Value{ddb.S, "yes"},
										"CA": ddb.Value{ddb.S, "yes"},
									},
								},
							},
						},
					},
				},
				"L1": {
					ddb.M, ddb.Item{
						"L2": ddb.Value{
							ddb.M, ddb.Item{
								"L3": ddb.Value{ddb.S, "L3value"},
								"list": ddb.Value{
									ddb.L, []ddb.Value{
										{ddb.S, "val0"},
										{ddb.S, "val1"},
									},
								},
							},
						},
					},
				},
				"foo": {
					ddb.M, ddb.Item{
						"foo": ddb.Value{ddb.S, "foo"},
					},
				},
				"alist": {
					ddb.L, []ddb.Value{
						{ddb.S, "v0"},
						{ddb.S, "v1"},
						{ddb.S, "v2"},
					},
				},
				"sublist": {
					ddb.L, []ddb.Value{
						{ddb.S, "s0"},
						{
							ddb.L, []ddb.Value{
								{ddb.S, "s1"},
								{
									ddb.L, []ddb.Value{
										{ddb.S, "s2"},
									},
								},
							},
						},
					},
				},
			},
		},
	},
}
