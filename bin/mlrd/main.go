// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"os/user"
	"syscall"
	"time"

	"github.com/mlrd-tech/mlrd"
	"github.com/mlrd-tech/mlrd/api"
	"github.com/mlrd-tech/mlrd/config"
	merr "github.com/mlrd-tech/mlrd/errors"
	"github.com/mlrd-tech/mlrd/mlog"
)

var (
	debug     = flag.Bool("debug", false, "debug log level")
	initcheck = flag.Bool("initcheck", false, "initialize and exit")
	sysConfig = flag.String("sys", "", "sys config file")
	schemas   = flag.Bool("schemas", false, "print SQL table schemas and exit")
	version   = flag.Bool("version", false, "print version and exit")
)

func usage() {
	fmt.Fprint(os.Stderr, "Usage: mlrd [flags] [table_config_file...]\n\nFlags:\n")
	flag.PrintDefaults()
}

func main() {
	flag.Usage = usage
	flag.Parse()

	if *version == true {
		fmt.Printf("mlrd v%s\n", mlrd.VERSION)
		os.Exit(0)
	}

	currentUser, err := user.Current()
	if err != nil {
		fmt.Fprintf(os.Stderr, "error checking uid\n: %s", err)
		os.Exit(1)

	}
	if currentUser.Uid == "0" {
		fmt.Fprintf(os.Stderr, "don't run mlrd as root\n")
		os.Exit(1)
	}

	// ----------------------------------------------------------------------
	// Sys config and logging

	// Load --sys config file, if any
	sys, err := config.LoadSystem(*sysConfig)
	if err != nil {
		fmt.Fprintf(os.Stderr, "invalid sys config: %s\n", err)
		os.Exit(1)
	}

	if *schemas {
		mlog.L = slog.New(slog.NewTextHandler(os.Stderr, nil))
		sys.Log.Level = "warn"
	}

	// Init log subsys first so code can start log.Debug|Info|Warn|Error
	if err := mlog.Init(sys.Log, *debug); err != nil {
		fmt.Fprintf(os.Stderr, "error initializing logging: %s\n", err)
		os.Exit(1)
	}

	mlog.Debug(mlog.INIT, "", "mlrd v%s", mlrd.VERSION)
	cwd, err := os.Getwd()
	mlog.Debug(mlog.INIT, "", "cwd %s", cwd)
	mlog.Debug(mlog.INIT, "", "-sys=%s", *sysConfig)

	// ----------------------------------------------------------------------
	// Load and validate table configs

	tables, err := config.LoadTables(sys, flag.Args(), true)
	if err != nil {
		mlog.Error(mlog.INIT, "", "config.LoadTables: %s", err)
		os.Exit(1)
	}

	// ----------------------------------------------------------------------
	// Initialize system: tables, clients, SQL stores, etc.

	a := api.NewAPI(mlrd.Ctx, sys, tables)

	if *schemas {
		a.PrintTables()
		return
	}

	apiDone, err := a.Start(*initcheck)
	if err != nil {
		tableName := ""
		if e, ok := err.(merr.Error); ok {
			tableName = e.Meta().TableName
		}
		if *initcheck {
			mlog.Error(mlog.INIT, tableName, "init check failed: %s", err)
		} else {
			mlog.Error(mlog.INIT, tableName, "api.Start: %s", err)
		}
		os.Exit(1)
	}

	if *initcheck {
		mlog.Info(mlog.INIT, "", "init check OK; ready to fly 🦆")
		return
	}

	// ----------------------------------------------------------------------
	// API online

	// Catch signals and shutdown gracefully
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)
	reason := "unknown"
	clean := false
	select {
	case reason = <-apiDone:
		clean = reason == api.CLEAN_SHUTDOWN
	case <-sigChan:
		reason = "caught signal"
		clean = true
	}

	mlrd.Stop()

	ctxShutdown, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	if err := a.Stop(ctxShutdown, reason); err != nil {
		mlog.Warn(mlog.INIT, "", "shutdown: %s: HTTP server error (ignoring): %s", reason, err)
	}
	cancel()

	if !clean {
		os.Exit(1)
	}

	// Clean shutdown, exit 0
}
