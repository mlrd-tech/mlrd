// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package config

import (
	"fmt"
	"time"

	"github.com/mlrd-tech/mlrd/aws"
	"github.com/mlrd-tech/mlrd/db"
	"github.com/mlrd-tech/mlrd/ff"
	"github.com/mlrd-tech/mlrd/limit"
	"github.com/mlrd-tech/mlrd/metrics"
	"github.com/mlrd-tech/mlrd/mlog"
	mtls "github.com/mlrd-tech/mlrd/tls"
	"github.com/mlrd-tech/mlrd/util"
)

type Sys struct {
	API        API
	Log        mlog.Config
	Metrics    metrics.Config
	AWS        aws.Account
	TableAdmin *TableAdmin `yaml:"table_admin,omitempty"`
	Limit      limit.Set
	Timeout    map[string]util.Duration `yaml:",omitempty"`
	Strict     *bool
}

func NewSys() *Sys {
	return &Sys{
		Metrics: metrics.Default(),
		Timeout: map[string]util.Duration{
			"http_read":       {S: "10s", D: 10 * time.Second},
			"http_write":      {S: "10s", D: 10 * time.Second},
			"control_request": {S: "10s", D: 10 * time.Second},
			"data_request":    {S: "2s", D: 2 * time.Second},
		},
	}
}

func (s *Sys) IsStrict() bool {
	return s.Strict == nil || *s.Strict
}

// ~~
// ~~ DO NOT mlog! mlog is initialized after sys config
// ~~

func (c *Sys) Finalize() error {
	util.SetEnvVars(c)
	util.SetEnvVars(&c.AWS)
	util.SetEnvVars(&c.Log)
	util.SetEnvVars(&c.Metrics)

	if err := c.API.Finalize(); err != nil {
		return err
	}

	if err := c.Log.Finalize(); err != nil {
		return err
	}

	if err := c.Metrics.Finalize(); err != nil {
		return err
	}

	if c.TableAdmin != nil {
		if err := c.TableAdmin.Finalize(); err != nil {
			return err
		}
	}

	if c.Timeout == nil {
		c.Timeout = map[string]util.Duration{}
	}

	limit.Sys = c.Limit

	return nil
}

type API struct {
	Addr string
	TLS  mtls.Config
}

func (c *API) Finalize() error {
	util.SetEnvVars(c)
	util.SetEnvVars(&c.TLS)

	if c.Addr == "" {
		c.Addr = "127.0.0.1:7999"
	}

	if err := c.TLS.Finalize(); err != nil {
		return fmt.Errorf("api.tls: %w", err)
	}
	if _, err := c.TLS.LoadServer(); err != nil { // validate
		return fmt.Errorf("api.tls: %w", err)
	}
	return nil
}

type TableAdmin struct {
	AWS       *aws.Account
	SQL       *db.Node
	ConfigDir string `yaml:"config_dir"`
}

func (c *TableAdmin) Finalize() error {
	util.SetEnvVars(c)
	util.SetEnvVars(&c.AWS)
	util.SetEnvVars(&c.SQL)
	if c.SQL != nil {
		if err := c.SQL.Finalize("", ff.Set{}); err != nil {
			return err
		}
	}
	return nil
}
