// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

// Package migration provides interfaces for migration code not provided in
// this repo.
package migration

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/mlrd-tech/mlrd/bg"
	"github.com/mlrd-tech/mlrd/db"
	"github.com/mlrd-tech/mlrd/ddb"
	merr "github.com/mlrd-tech/mlrd/errors"
	"github.com/mlrd-tech/mlrd/metrics"
	"github.com/mlrd-tech/mlrd/store"
	"github.com/mlrd-tech/mlrd/util"
)

var NewGuide Factory

var ErrNotSupported = errors.New("migration not supported")

type Args struct {
	TableName       string
	TableMetrics    *metrics.Recorder
	TableReadOnly   *atomic.Bool
	MigrationConfig *Config
	DDBTable        *ddb.Table
	DDBClient       *ddb.Client
	SQLStore        store.SQL
	Background      *bg.JobRunner
	FleetReady      func(context.Context, byte) error
}

type Factory interface {
	Make(Args) Guide
}

type Guide interface {
	Init(context.Context) (bool, error)
	Stop(context.Context) error
	Steps() (byte, byte)
	Online(bool)
	ReadEnter() byte
	WriteEnter() (byte, bool)
	WriteReturn()
	TxW(context.Context, *ddb.WriteItem) (*ddb.WriteItemOutput, merr.Error)
	Read2(byte, ddb.Projector) byte
	Readfill(context.Context, ddb.Item)
	ShadowRead(context.Context, ddb.Item) error
}

const (
	READ2_NONE byte = iota
	READ2_READFILL
	READ2_SHADOW_READ
)

type Config struct {
	Step              string
	Fence             Fence         `yaml:"fence,omitempty"`
	WriteLog          WriteLog      `yaml:"write_log,omitempty"`
	OfflineLimit      util.Duration `yaml:"offline_limit"`
	Readfill          byte
	ReadfillProjected bool `yaml:"readfill_projected"`
	ShadowRead        byte `yaml:"shadow_read"`
	StepNo            byte `yaml:"-"`
}

type WriteLog struct {
	Store     *db.Node
	KeepTime  util.Duration `yaml:"keep_time"`
	WatchTime util.Duration `yaml:"watch_time"`
}

type Fence struct {
	Store *db.Node
}

func (c *Config) Finalize(db db.Node) error {
	if c.WriteLog.Store == nil {
		c.WriteLog.Store = &db
	}
	c.WriteLog.KeepTime.Default("20s")
	c.WriteLog.WatchTime.Default("2m")

	if c.Fence.Store == nil {
		c.Fence.Store = &db
	}

	if c.Readfill > 100 {
		return fmt.Errorf("migration.readfill > 100, must be 0-100 (percent)")
	}

	if c.ShadowRead > 100 {
		return fmt.Errorf("migration.shadow_read > 100, must be 0-100 (percent)")
	}

	if c.OfflineLimit.D == 0 {
		c.OfflineLimit.S = "4s"
		c.OfflineLimit.D = 4 * time.Second
	}

	return nil
}
