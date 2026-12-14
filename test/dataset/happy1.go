// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package dataset

import (
	"github.com/mlrd-tech/mlrd/ddb"
	"github.com/mlrd-tech/mlrd/test"
)

var Happy1SQLInjection = "d); DROP TABLE `h.ppy-1_1`; --"

var Happy1 = test.Dataset{
	TableName: "h.ppy-1",
	Config:    test.File("config/happy1.yaml"),
	PkAttrib:  "🤣",
	Rows: []test.Row{
		{"hah", "", ddb.Item{"🤣": {ddb.S, "hah"}, "😀": {ddb.N, "1"}, Happy1SQLInjection: {ddb.S, "a"}}},
		{"hehe", "", ddb.Item{"🤣": {ddb.S, "hehe"}, "😀": {ddb.N, "2"}, Happy1SQLInjection: {ddb.S, "b"}}},
		{"lol", "", ddb.Item{"🤣": {ddb.S, "lol"}, "😀": {ddb.N, "3"}, Happy1SQLInjection: {ddb.S, "c"}}},
	},
}
