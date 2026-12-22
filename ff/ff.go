// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

// Package ff provides feature flags that can (but shouldn't) be disabled in a
// config file.
package ff

import (
	"fmt"
	"slices"
)

const (
	SQL_CHECK_TABLE          = `sql-check-table`
	SQL_CREATE_TABLE         = `sql-create-table`
	SQL_CHECK_INDEXES        = `sql-check-indexes`
	SQL_CREATE_INDEXES       = `sql-create-indexes`
	SQL_INDEX_VISIBLE_WARN   = "sql-index-visible-warning"
	SQL_INDEX_INVISIBLE_WARN = "sql-index-invisible-warning"
	AWS_AUTO_REGION          = "aws-auto-region"
	AWS_RDS_TLS              = "aws-rds-tls"
	DDB_AUTO_TABLE           = "ddb-auto-table"
	MYSQL_TLS                = "mysql-tls"
	SAFE_LOGGING             = "safe-logging"
	SAFE_PASSWORD            = "safe-password"
	LOG_KEY_REDACTION        = "log-key-redaction"
)

var flags = map[string]bool{
	SQL_CHECK_TABLE:          true,
	SQL_CHECK_INDEXES:        true,
	SQL_CREATE_TABLE:         true,
	SQL_CREATE_INDEXES:       true,
	SQL_INDEX_VISIBLE_WARN:   true,
	SQL_INDEX_INVISIBLE_WARN: true,
	AWS_AUTO_REGION:          true,
	AWS_RDS_TLS:              true,
	DDB_AUTO_TABLE:           true,
	MYSQL_TLS:                true,
	SAFE_LOGGING:             true,
	SAFE_PASSWORD:            true,
	LOG_KEY_REDACTION:        true,
}

type Set []string

func (s Set) Validate() error {
	for _, f := range s {
		if !flags[f] {
			return fmt.Errorf("unknown flag: %s", f)
		}
	}
	return nil
}

func (s Set) Enabled(f string) bool {
	return !slices.Contains(s, f)
}

func (s Set) Disabled(f string) bool {
	return slices.Contains(s, f)
}

func (s Set) Add(flags ...string) Set {
	return append(s, flags...)
}

type Subset map[string]bool

func (ss Subset) Enabled(f string) bool {
	disabled, ok := ss[f]
	if !ok {
		panic("not using " + f)
	}
	return !disabled
}

func (ss Subset) Disabled(f string) bool {
	disabled, ok := ss[f]
	if !ok {
		panic("not using " + f)
	}
	return disabled
}

func (s Set) Using(flags ...string) map[string]bool {
	ss := make(map[string]bool, len(flags))
	for _, f := range flags {
		ss[f] = s.Disabled(f)
	}
	return ss
}
