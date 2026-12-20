// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package config

import (
	"fmt"

	"github.com/mlrd-tech/mlrd/db"
	"github.com/mlrd-tech/mlrd/ddb"
	"github.com/mlrd-tech/mlrd/ff"
	"github.com/mlrd-tech/mlrd/heartbeat"
	"github.com/mlrd-tech/mlrd/limit"
	"github.com/mlrd-tech/mlrd/metrics"
	"github.com/mlrd-tech/mlrd/migration"
	"github.com/mlrd-tech/mlrd/mlog"
	"github.com/mlrd-tech/mlrd/shard"
	"github.com/mlrd-tech/mlrd/util"
)

// Table config is one parsed config file specified on the command line.
// The only top-level section strictly required is `ddb`:
//
//	ddb:
//	  table_name: "Albums"
//
// If only `ddb` is set, the table runs in mode 0: DDB-only (mlrd runs as a
// semi-transparent proxy between client and DDB). The `sql` section must be
// set to enable mode 5: SQL-only. When optional `migration` section is set,
// both `ddb` and `sql` are required and mlrd runs in migration modes that
// requires a proprietary build (see https://mlrd.tech for details).
//
// After parsing a config file into a Table, Finalize must be called to validate
// the config--this is done automatically by LoadTables.
type Table struct {
	DDB       *ddb.Table
	SQL       *db.Config
	Metrics   *metrics.Config
	Migration *migration.Config `yaml:"migration,omitempty" json:",omitempty"`
	Heartbeat *heartbeat.Config `yaml:"heartbeat,omitempty" json:",omitempty"`
	Sharding  *shard.Config     `yaml:"sharding,omitempty"  json:",omitzero"`
	Flags     ff.Set            `yaml:"disable,omitempty"   json:",omitempty"`
	Limit     limit.Set         `yaml:",omitempty"          json:",omitempty"`
	ReadOnly  bool              `yaml:"read_only"           json:"read_only"`
	Mode      byte              `yaml:"-"                   json:"-"`
}

func (c *Table) Finalize(sys *Sys) error {
	util.SetEnvVars(c)

	// LoadTables already verified ddb != nil and ddb.table_name != ""
	tableName := c.DDB.TableName

	if !ddb.ValidTableName(tableName) {
		return fmt.Errorf("invalid table name: %s", tableName)
	}

	// -- DDB (table) -------------------------------------------------------
	// If primary key not defined, then ddb.Client will auto-define it unless
	// that feature is disabled, which would make the table unusable, so error
	pk := c.DDB.PrimaryKey
	if (pk == nil || pk.PartitionKey == "") && c.Flags.Disabled(ff.DDB_AUTO_TABLE) {
		return fmt.Errorf("table primary key not defined and DDB auto-table (%s) disabled; define the primary key in the table config file, or enable auto-table", ff.DDB_AUTO_TABLE)
	}
	if err := c.DDB.Finalize(c.Flags); err != nil {
		return fmt.Errorf("ddb: %s", err)
	}

	// -- SQL ---------------------------------------------------------------
	var sqlPrimary db.Node
	if c.SQL != nil {
		if err := c.SQL.Finalize(tableName, c.Flags); err != nil {
			return fmt.Errorf("sql: %s", err)
		}
		sqlPrimary = c.SQL.Node // copy
	}

	// -- Metrics -----------------------------------------------------------
	if c.Metrics == nil {
		c.Metrics = &sys.Metrics
		mlog.Debug(mlog.INIT, tableName, "metrics: sys")
	} else {
		if err := c.Metrics.Finalize(); err != nil {
			return fmt.Errorf("metrics: %s", err)
		}
		mlog.Debug(mlog.INIT, tableName, "metrics: %v", *c.Metrics)
	}

	// -- Migration ---------------------------------------------------------
	if c.Migration != nil {
		if c.SQL == nil {
			return fmt.Errorf("migration config requires sql config (sql not defined)")
		}

		if err := c.Migration.Finalize(tableName, c.Flags, sqlPrimary); err != nil {
			return fmt.Errorf("migration: %s", err)
		}

		mode, ok := MigrationStep[c.Migration.Step]
		if !ok {
			return fmt.Errorf("invalid migration.step: %s", c.Migration.Step)
		}
		c.Mode = mode
		c.Migration.StepNo = mode
		mlog.Info(mlog.INIT, tableName, "migration step: %s (%d)", c.Migration.Step, c.Migration.StepNo)

		// Migration requires heartbeat, so default to data SQL store if not set
		if c.Heartbeat == nil {
			c.Heartbeat = &heartbeat.Config{
				SQL: &sqlPrimary,
			}
		}
	} else {
		if c.SQL != nil { // ddb + sql
			c.Mode = MODE_5_SQL
			mlog.Info(mlog.INIT, tableName, "table mode: sql")
		} else { // ddb only
			c.Mode = MODE_0_DDB
			mlog.Info(mlog.INIT, tableName, "table mode: ddb")
		}
	}

	// -- Heartbeat ---------------------------------------------------------
	if c.Heartbeat != nil {
		if err := c.Heartbeat.Finalize(tableName, c.Flags, sqlPrimary); err != nil {
			return fmt.Errorf("heartbeat: %s", err)
		}
	}

	// -- Sharding ----------------------------------------------------------
	if c.Mode != MODE_0_DDB {
		if c.Sharding == nil {
			c.Sharding = &shard.Config{} // defaults to mono shard
		}
		if err := c.Sharding.Finalize(tableName, c.Flags, sqlPrimary); err != nil {
			return fmt.Errorf("sharding: %s", err)
		}
	}

	// -- Feature Flags -----------------------------------------------------
	if len(c.Flags) > 0 {
		if err := c.Flags.Validate(); err != nil {
			return err
		}
	}
	mlog.Debug(mlog.INIT, tableName, "disabled: %v", c.Flags)

	return nil
}

const (
	MODE_0_DDB byte = iota

	// Migration steps
	MODE_1_BACKFILL
	MODE_2_SYNC
	MODE_3_PRE_SQL
	MODE_4_SQL

	MODE_5_SQL
)

var MigrationStep = map[string]byte{
	"backfill": MODE_1_BACKFILL,
	"sync":     MODE_2_SYNC,
	"pre-sql":  MODE_3_PRE_SQL,
	"sql":      MODE_4_SQL,
}

var ModeName = map[byte]string{
	MODE_0_DDB:      "ddb",
	MODE_1_BACKFILL: "backfill",
	MODE_2_SYNC:     "sync",
	MODE_3_PRE_SQL:  "pre-sql",
	MODE_4_SQL:      "sql",
	MODE_5_SQL:      "sql",
}
