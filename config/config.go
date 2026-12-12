// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

// Config provides base config file structures and functions to read and parse
// config files from disk. Table is the most important: it represents a DDB
// table, both SQL and DDB. Most config structures link to other package config
// structures. By convention, a config struct has a Validate method that must
// be called and return nil (config is valid) to make it ready for use.
package config

import (
	"fmt"
	"os"

	"gopkg.in/yaml.v3"

	"github.com/mlrd-tech/mlrd/mlog"
)

func LoadSystem(sysFile string) (*Sys, error) {
	// Do not log, let main.go handle errors
	sys := NewSys()
	if sysFile != "" {
		contents, err := os.ReadFile(sysFile)
		if err != nil {
			return nil, err
		}
		if err := yaml.Unmarshal(contents, sys); err != nil {
			return nil, err
		}
	}
	err := sys.Finalize()
	return sys, err
}

func LoadTables(sys *Sys, files []string, finalize bool) (map[string]*Table, error) {
	// OK to log because main.go initialized log subsys after LoadSystem
	// and before this func
	tables := map[string]*Table{}
	seen := map[string]string{}
	for _, fileName := range files {
		mlog.Debug(mlog.INIT, "", "load %s", fileName)

		contents, err := os.ReadFile(fileName)
		if err != nil {
			return nil, err
		}

		cfg := &Table{}
		if err := yaml.Unmarshal(contents, cfg); err != nil {
			return nil, err
		}

		// Verify minimum config
		if cfg.DDB == nil {
			return nil, fmt.Errorf("%s: ddb section not set", fileName)
		}
		if cfg.DDB.TableName == "" {
			return nil, fmt.Errorf("%s: ddb.table_name not set", fileName)
		}
		tableName := cfg.DDB.TableName // for brevity

		// Check for duplicate table name
		if f, ok := seen[tableName]; ok {
			return nil, fmt.Errorf("%s: duplicate table name: %s, first loaded from %s", fileName, tableName, f)
		}
		seen[tableName] = fileName
		mlog.Info(mlog.INIT, tableName, "table config file: %s", fileName)

		// Finalize and save table config
		if finalize {
			if err := cfg.Finalize(sys); err != nil {
				return nil, fmt.Errorf("%s: %s", fileName, err)
			}
		}
		tables[tableName] = cfg
	}

	return tables, nil
}
