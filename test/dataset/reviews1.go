// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-identifier: Apache-2.0

package dataset

import (
	"github.com/mlrd-tech/mlrd/ddb"
	"github.com/mlrd-tech/mlrd/test"
)

var Reviews1 = test.Dataset{
	TableName: "reviews",
	Config:    test.File("config/reviews.yaml"),
	PkAttrib:  "id",
	PkCode:    ddb.N,
	Rows: []test.Row{
		// ............................................................. Test needs to set ttl before loading
		{"1", "", ddb.Item{"id": {ddb.N, "1"}, "user": {ddb.S, "alice"}, "ttl": {ddb.N, "0"}, "review": {ddb.S, "fantastic"}}},
		{"2", "", ddb.Item{"id": {ddb.N, "2"}, "user": {ddb.S, "bruce"}, "ttl": {ddb.N, "0"}}},
		{"3", "", ddb.Item{"id": {ddb.N, "3"}, "user": {ddb.S, "chuck"}, "ttl": {ddb.N, "0"}, "review": {ddb.S, "amazing"}}},
	},
}
