// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package dataset

import (
	"github.com/mlrd-tech/mlrd/ddb"
	"github.com/mlrd-tech/mlrd/test"
)

var Complex1 = test.Dataset{
	TableName: "GenericPk",
	Config:    test.File("config/generic-pk.yaml"),
	PkAttrib:  "Id",
	SkAttrib:  "",
	Rows: []test.Row{
		{
			"projection1",
			"",
			ddb.Item{
				"Id":      {ddb.S, "projection1"},
				"aString": {ddb.S, "val1"},
				"aNumber": {ddb.S, "1"},
				"aMap": {
					ddb.M, ddb.Item{
						"aString": {ddb.S, "val2"},
						"aMap": {
							ddb.M, ddb.Item{
								"aString": {ddb.S, "val3"},
							},
						},
					},
				},
				"aList": {
					ddb.L, []ddb.Value{
						{ddb.S, "val4"},
						{ddb.S, "val5"},
					},
				},
			},
		},
		{
			"every-data-type",
			"",
			ddb.Item{
				"Id":         ddb.Value{ddb.S, "every-data-type"},
				"aBinary":    ddb.Value{ddb.B, test.B("DQ4KDQsODg8=")},
				"aBinarySet": ddb.Value{ddb.BS, ddb.NewSet("DAAMAAwPDw8=", "DQ4KDQsODg8=")},
				"aBoolTrue":  ddb.Value{ddb.BOOL, true},
				"aList": ddb.Value{
					ddb.L, []ddb.Value{
						{ddb.S, "string1"},
						{ddb.N, "1"},
						{ddb.L, []ddb.Value{
							{ddb.S, "string2"},
							{ddb.N, "2"},
						}},
					},
				},
				"aMap": ddb.Value{
					ddb.M, ddb.Item{
						"val1": ddb.Value{ddb.S, "string3"},
						"val2": ddb.Value{
							ddb.M, ddb.Item{
								"val3": ddb.Value{ddb.N, "3"},
							},
						},
					},
				},
				"aNull":      ddb.Value{ddb.NULL, true},
				"aNumber":    ddb.Value{ddb.N, "4"},
				"aNumberSet": ddb.Value{ddb.NS, ddb.NewSet("5", "6")},
				"aString":    ddb.Value{ddb.S, "string4"},
				"aStringSet": ddb.Value{ddb.SS, ddb.NewSet("string5")},
			},
		},
		{
			"path-value",
			"",
			ddb.Item{
				"Id":   ddb.Value{ddb.S, "path-value"},
				"s1":   ddb.Value{ddb.S, "s1"},
				"s2":   ddb.Value{ddb.S, "s2"},
				"n1":   ddb.Value{ddb.N, "1"},
				"n2":   ddb.Value{ddb.N, "2"},
				"n100": ddb.Value{ddb.N, "100"},
				"L1": ddb.Value{ddb.L, []ddb.Value{
					{ddb.S, "s2"},
					{ddb.N, "2"},
					{ddb.N, "100"},
				}},
				"M1": ddb.Value{ddb.M, ddb.Item{
					"s2":   {ddb.S, "s2"},
					"n2":   {ddb.N, "2"},
					"n100": {ddb.N, "100"},
				}},
				"foo":   ddb.Value{ddb.S, "foo"},
				"foo1":  ddb.Value{ddb.S, "foo"},
				"foo2":  ddb.Value{ddb.S, "foo"},
				"bar":   ddb.Value{ddb.S, "bar"},
				"cost":  ddb.Value{ddb.N, "50"},
				"price": ddb.Value{ddb.N, "30"},
				"sn1":   ddb.Value{ddb.S, "1"},
				"sn100": ddb.Value{ddb.S, "100"},
				"sn50":  ddb.Value{ddb.S, "50"},
				"sn99":  ddb.Value{ddb.S, "99"},
			},
		},
	},
}
