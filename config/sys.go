// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package config

import (
	"fmt"
	"os"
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

// TableAdmin defines the access and/or credentials to add and remove tables.
// For security, it's nil by default. When defined, it's best to use least
// privilieges: admin can only add/remove tables, and data (user) can only
// read/write data.
type TableAdmin struct {
	AWS       *AWSAdmin
	SQL       *SQLAdmin
	ConfigDir string `yaml:"config_dir"`
}

type AWSAdmin struct {
	DDL  aws.Account
	Data aws.Account
}

type SQLAdmin struct {
	DDL  db.Node
	Data db.Node
}

func (c *TableAdmin) Finalize() error {
	util.SetEnvVars(c)
	util.SetEnvVars(c.AWS)
	util.SetEnvVars(c.SQL)
	if c.AWS == nil && c.SQL == nil {
		return fmt.Errorf("table_admin: must define sql, aws, or both")
	}
	if c.SQL != nil {
		if c.SQL.Data.Username == "" {
			return fmt.Errorf("table_admin.sql.data.username must be defined")
		}
		if err := c.SQL.DDL.Finalize("", ff.Set{}); err != nil {
			return fmt.Errorf("table_admin.sql.admin: %s", err)
		}
		if err := c.SQL.Data.Finalize("", ff.Set{}); err != nil {
			return fmt.Errorf("table_admin.sql.data: %s", err)
		}
	}

	// Config dir must be writable only by owner: 0700 for write access but
	// config files are written 0600
	if dir := c.ConfigDir; dir != "" {
		fi, err := os.Stat(dir)
		if err != nil {
			return fmt.Errorf("table_admin.config_dir: %s", err)
		}
		if !fi.IsDir() {
			return fmt.Errorf("table_admin.config_dir %s is not a directory", dir)
		}
		if perm := fi.Mode().Perm(); perm&0o077 != 0 {
			return fmt.Errorf("table_admin.config_dir: %s has permissions %04o, must be accessible only by owner (chmod 700)", dir, perm)
		}
	}
	return nil
}
