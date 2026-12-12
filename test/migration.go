// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package test

import "github.com/mlrd-tech/mlrd/config"

type MigrationHarness interface {
	InitTable(string, byte, *config.Table) error
}

type MigrationHarnessFactory interface {
	Make(*Harness) MigrationHarness
}

var MGF MigrationHarnessFactory
