// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package dataset

import (
	"github.com/mlrd-tech/mlrd/test"
)

var EmptyPk = test.Dataset{
	TableName: "GenericPk",
	Config:    test.File("config/generic-pk.yaml"),
	PkAttrib:  "Id",
	SkAttrib:  "",
	Rows:      []test.Row{},
}
