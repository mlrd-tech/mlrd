// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

// Package mlog provides subsystem-based structured logging. It wraps Go slog
// to automatically add mlrd attributes, like subsystem and table name.
// All logging should use mlog, not Go log or slog, because it's expected that
// logs are sent to an aggregator. By default, mlrd prints logs to STDOUT.
package mlog

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"

	"github.com/mlrd-tech/mlrd/util"
)

var (
	L           = slog.New(slog.NewTextHandler(os.Stdout, nil))
	subsysLevel = make([]int, subsysCount)
)

const (
	lerror = 3
	lwarn  = 2
	linfo  = 1
	ldebug = 0
)

type Config struct {
	File   string
	Text   bool
	Level  string
	Subsys map[string]string
}

func (c *Config) Finalize() error {
	util.SetEnvVars(c)
	if c.Level != "" && levelNo(c.Level) == -1 {
		return fmt.Errorf("invalid log.level: %s (valid: error, warn, info, debug)", c.Level)
	}
	for s, l := range c.Subsys {
		if _, ok := num[s]; !ok {
			return fmt.Errorf("invalid log.subsys: %s", s)
		}
		if levelNo(l) == -1 {
			return fmt.Errorf("invalid log.subsys.%s level: %s (valid: error, warn, info, debug)", s, l)
		}
	}
	return nil
}

func Init(cfg Config, debug bool) error {
	var w io.Writer
	if cfg.File != "" {
		f, err := os.OpenFile(cfg.File, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			return err
		}
		w = f
	} else {
		w = os.Stdout
	}

	var logHandler slog.Handler
	opts := &slog.HandlerOptions{Level: slog.LevelDebug, AddSource: false}
	if cfg.Text {
		logHandler = slog.NewTextHandler(w, opts)
	} else {
		logHandler = slog.NewJSONHandler(w, opts)
	}
	L = slog.New(logHandler)

	n := int(subsysCount)

	// If forced global debug, set all subsys and return--ignore config
	if debug {
		for i := range n {
			subsysLevel[i] = ldebug
		}
		return nil
	}

	// Set default level if given, else boot=info, rest=warn
	if cfg.Level != "" {
		d := levelNo(cfg.Level)
		for i := range n {
			subsysLevel[i] = d
		}
	} else {
		for i := range n {
			switch i {
			case int(INIT):
				subsysLevel[i] = linfo
			default:
				subsysLevel[i] = lwarn
			}
		}
	}

	// Set configured subsystem levels, if any, i.e. config overrides defaults
	for name, level := range cfg.Subsys {
		n := Number(name)
		subsysLevel[n] = levelNo(level)
	}

	return nil
}

func levelNo(s string) int {
	switch strings.ToLower(s) {
	case "error":
		return lerror
	case "warn":
		return lwarn
	case "info":
		return linfo
	case "debug":
		return ldebug
	}
	return -1
}

// --------------------------------------------------------------------------

func Error(s Subsys, tableName string, f string, v ...any) {
	ll(slog.LevelError, s.String(), tableName, f, v...)
}

func Warn(s Subsys, tableName string, f string, v ...any) {
	if lwarn < subsysLevel[byte(s)] {
		return
	}
	ll(slog.LevelWarn, s.String(), tableName, f, v...)
}

func Info(s Subsys, tableName string, f string, v ...any) {
	if linfo < subsysLevel[byte(s)] {
		return
	}
	ll(slog.LevelInfo, s.String(), tableName, f, v...)
}

func Debug(s Subsys, tableName string, f string, v ...any) {
	if ldebug < subsysLevel[byte(s)] {
		return
	}
	ll(slog.LevelDebug, s.String(), tableName, f, v...)
}

func ll(level slog.Level, subsys, tableName, f string, v ...any) {
	msg := fmt.Sprintf(f, v...)
	attrs := make([]slog.Attr, 0, 2)
	attrs = append(attrs, slog.Any("subsys", subsys))
	if tableName != "" {
		attrs = append(attrs, slog.Any("table", tableName))
	}
	L.LogAttrs(
		context.Background(),
		level,
		msg,
		attrs...,
	)
}

// Print implements go-sql-driver/mysql.Logger interface.

type driver struct{}

var MySQLDriver driver

func (d driver) Print(v ...any) {
	Warn(SQL, "", "go-sql-driver/mysql: %s", v)
}
