// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"log"
	"os"
	"strings"

	"github.com/mlrd-tech/mlrd/config"
	"github.com/mlrd-tech/mlrd/test"
	"github.com/mlrd-tech/mlrd/test/dataset"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintf(os.Stderr, "no test data specified\n")
		os.Exit(1)
	}

	datasets := []test.Dataset{}
	for _, a := range os.Args[1:] {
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
		Mode: config.MODE_5_SQL,
	}
	h.Init(datasets...)
	for _, ds := range datasets {
		h.Load(ds, false, true)
	}
}
