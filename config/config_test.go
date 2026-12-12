// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package config_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/go-test/deep"

	"github.com/mlrd-tech/mlrd/config"
	"github.com/mlrd-tech/mlrd/db"
	"github.com/mlrd-tech/mlrd/ddb"
	"github.com/mlrd-tech/mlrd/heartbeat"
	"github.com/mlrd-tech/mlrd/metrics"
	"github.com/mlrd-tech/mlrd/migration"
	"github.com/mlrd-tech/mlrd/mlog"
	"github.com/mlrd-tech/mlrd/test"
	"github.com/mlrd-tech/mlrd/util"
)

func TestLoadTables(t *testing.T) {
	// Bare minimum: every table config file in test/config/ should load
	// without error and return 1 table config
	files, err := os.ReadDir(filepath.Join(test.Dir, "config"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		p := filepath.Join(test.Dir, "config", f.Name())
		cfgs, err := config.LoadTables(&config.Sys{}, []string{p}, true)
		if err != nil {
			t.Error(err)
		}
		if len(cfgs) != 1 {
			t.Errorf("got %d table config, expected 1", len(cfgs))
		}
	}
}

func Test_TableConfig_Albums(t *testing.T) {
	p := filepath.Join(test.Dir, "config", "albums.yaml")
	sys := config.NewSys()
	got, err := config.LoadTables(sys, []string{p}, true)
	if err != nil {
		t.Fatal(err)
	}
	sqlConfig := db.Config{
		Node: db.Node{ // embedded/inline
			Username:  db.DEFAULT_USER,
			Password:  "reset by test.Harness",
			Db:        db.DEFAULT_DB,
			TableName: "Albums",
			MaxConn:   db.DEFAULT_MAX_CONN,
			MaxIdle:   db.DEFAULT_MAX_IDLE,
			Type:      db.MYSQL,
		},
	}

	expect := map[string]*config.Table{
		"Albums": {
			Mode: config.MODE_1_BACKFILL,
			Migration: &migration.Config{
				Step:   "backfill",
				StepNo: config.MODE_1_BACKFILL,
				Fence: migration.Fence{
					Store: &sqlConfig.Node,
				},
				WriteLog: migration.WriteLog{
					Store:     &sqlConfig.Node,
					KeepTime:  util.Duration{"20s", time.Duration(20 * time.Second)},
					WatchTime: util.Duration{"2m", time.Duration(2 * time.Minute)},
				},
				OfflineLimit: util.Duration{"4s", time.Duration(4 * time.Second)},
			},
			Heartbeat: &heartbeat.Config{
				SQL:   &sqlConfig.Node,
				Alive: util.Duration{"1s", time.Duration(1 * time.Second)},
				Dead:  util.Duration{"8s", time.Duration(8 * time.Second)},
			},
			SQL: &sqlConfig,
			DDB: &ddb.Table{
				TableName: "Albums",
				PrimaryKey: &ddb.Index{
					PartitionKey: "S,Artist",
					SortKey:      "S,Title",
					PkName:       "Artist",
					PkCode:       ddb.S,
					SkName:       "Title",
					SkCode:       ddb.S,
				},
				Indexes: map[string]*ddb.Index{
					"Year": {
						PartitionKey: "N,Year",
						PkName:       "Year",
						PkCode:       ddb.N,
						Project:      "ALL",
					},
				},
				KeyCodes: map[string]ddb.Code{
					"Artist": ddb.S,
					"Title":  ddb.S,
					"Year":   ddb.N,
				},
			},
			Metrics: &sys.Metrics,
			Sharding: &db.Sharding{
				Method: `mono`,
				Lease: db.Lease{
					SQL: sqlConfig.Node,
				},
			},
		},
	}
	if diff := deep.Equal(got, expect); diff != nil {
		test.Dump(t, "", got)
		t.Error(diff)
	}
}

func Test_SysConfig(t *testing.T) {
	p := filepath.Join(test.Dir, "sysconfig", "all.yaml")
	got, err := config.LoadSystem(p)
	if err != nil {
		t.Fatal(err)
	}
	expect := &config.Sys{
		API: config.API{
			Addr: "10.0.0.1:8000",
		},
		Log: mlog.Config{
			Text:  true,
			Level: "error",
			Subsys: map[string]string{
				"init": "debug",
			},
		},
		Metrics: metrics.Config{
			Endpoint:    "http://10.0.0.9:1234",
			Freq:        "1s",
			D:           time.Duration(1 * time.Second),
			Percentiles: []float64{95, 99},
			Sampling: metrics.Sample{
				ResponseTime: 4,
			},
		},
		TableAdmin: &config.TableAdmin{
			ConfigDir: "test/",
		},
		Timeout: map[string]util.Duration{
			"http_read":       {S: "10s", D: 10 * time.Second},
			"http_write":      {S: "10s", D: 10 * time.Second},
			"control_request": {S: "10s", D: 10 * time.Second},
			"data_request":    {S: "2s", D: 2 * time.Second},
		},
	}
	if diff := deep.Equal(got, expect); diff != nil {
		test.Dump(t, "", got)
		t.Error(diff)
	}
}
