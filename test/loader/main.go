// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"strings"

	"github.com/mlrd-tech/mlrd/config"
	"github.com/mlrd-tech/mlrd/migration"
	"github.com/mlrd-tech/mlrd/test"
	"github.com/mlrd-tech/mlrd/test/dataset"
)

func main() {
	mode := flag.Uint("mode", uint(config.MODE_5_SQL), "table mode: 0=load DDB, 1-4=load DDB and SQL, 5=load SQL")
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), "Usage: loader [--mode N] dataset...\n")
		flag.PrintDefaults()
	}
	flag.Parse()
	if *mode > uint(config.MODE_5_SQL) {
		log.Fatalf("invalid --mode %d: must be 0 to 5", *mode)
	}
	if migration.NewGuide == nil && *mode > uint(config.MODE_0_DDB) && *mode < uint(config.MODE_5_SQL) {
		log.Fatalf("--mode %d: %s", *mode, migration.ErrNotSupported)
	}
	if flag.NArg() == 0 {
		fmt.Fprintf(os.Stderr, "no test data specified\n")
		os.Exit(1)
	}

	datasets := []test.Dataset{}
	for _, a := range flag.Args() {
		switch strings.ToLower(a) {
		case "albums1":
			datasets = append(datasets, dataset.Albums1)
		case "complex1":
			datasets = append(datasets, dataset.Complex1)
		case "deep_path1":
			datasets = append(datasets, dataset.DeepPath1)
		case "deep_path2":
			datasets = append(datasets, dataset.DeepPath2)
		case "madonna80s":
			datasets = append(datasets, dataset.Madonna80s)
		case "patbenatar":
			datasets = append(datasets, dataset.PatBenatar)
		case "tina80s":
			datasets = append(datasets, dataset.Tina80s)
		case "sets1":
			datasets = append(datasets, dataset.Sets1)
		case "books1":
			datasets = append(datasets, dataset.Books1)
		case "list_challenge1":
			datasets = append(datasets, dataset.ListChallenge1)
		case "reviews1":
			datasets = append(datasets, dataset.Reviews1)
		case "happy1":
			datasets = append(datasets, dataset.Happy1)
		default:
			log.Fatalf("unknown dataset: %s (must match dataset/*)", a)
		}
	}

	h := &test.Harness{
		Test: test.Log{},
		Mode: byte(*mode),
	}
	h.Init(datasets...)

	// Load only the stores that the mode uses: 0=DDB, 1-4=both, 5=SQL
	loadDDB := h.Mode != config.MODE_5_SQL
	loadSQL := h.Mode != config.MODE_0_DDB
	for _, ds := range datasets {
		h.Load(ds, loadDDB, loadSQL)
	}
}
