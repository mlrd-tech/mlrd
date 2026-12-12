// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"testing"

	"github.com/mlrd-tech/mlrd/config"
	"github.com/mlrd-tech/mlrd/migration"
	"github.com/mlrd-tech/mlrd/test"
	"github.com/mlrd-tech/mlrd/test/dataset"
)

func Test_MySQL_Mode_5_SQL(t *testing.T) {
	h := &test.Harness{
		Test:      t,
		Mode:      config.MODE_5_SQL,
		DataStore: "mysql",
	}
	h.Init(dataset.Albums1)
	h.Run(Suite{})
}

func Test_MySQL_Mode_4_SQL(t *testing.T) {
	if migration.NewGuide == nil {
		t.Skip("migration not supported")
	}
	h := &test.Harness{
		Test:      t,
		Mode:      config.MODE_4_SQL,
		DataStore: "mysql",
	}
	h.Init(dataset.Albums1)
	h.Run(Suite{})
}

func Test_MySQL_Mode_3_PreSQL(t *testing.T) {
	if migration.NewGuide == nil {
		t.Skip("migration not supported")
	}
	h := &test.Harness{
		Test:      t,
		Mode:      config.MODE_3_PRE_SQL,
		DataStore: "mysql",
		// Enable 100% shadow read and create secondary SQL store so test can
		// modify SQL rows directly to make shadow read diffs
		Configure: func(ds test.Dataset, testTable string, tc *config.Table) {
			tc.Migration.ShadowRead = 100
		},
	}
	h.Init(dataset.Albums1)
	h.Run(Suite{})
}

func Test_MySQL_Mode_2_Sync(t *testing.T) {
	if migration.NewGuide == nil {
		t.Skip("migration not supported")
	}
	h := &test.Harness{
		Test:      t,
		Mode:      config.MODE_2_SYNC,
		DataStore: "mysql",
		Configure: func(ds test.Dataset, testTable string, tc *config.Table) {
			tc.Migration.Readfill = 100
			tc.Migration.ReadfillProjected = true
		},
	}
	h.Init(dataset.Albums1)
	h.Run(Suite{})
}

func Test_MySQL_Mode_1_Backfill(t *testing.T) {
	if migration.NewGuide == nil {
		t.Skip("migration not supported")
	}
	h := &test.Harness{
		Test:      t,
		Mode:      config.MODE_1_BACKFILL,
		DataStore: "mysql",
	}
	h.Init(dataset.Albums1)
	h.Run(Suite{})
}

func Test_MySQL_Mode_0_DDB(t *testing.T) {
	h := &test.Harness{
		Test:      t,
		Mode:      config.MODE_0_DDB,
		DataStore: "mysql",
	}
	h.Init(dataset.Albums1)
	h.Run(Suite{})
}
