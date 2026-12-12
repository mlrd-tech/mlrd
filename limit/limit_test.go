// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package limit_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/mlrd-tech/mlrd/limit"
	"github.com/mlrd-tech/mlrd/test"
	"gopkg.in/yaml.v3"
)

func TestInt64(t *testing.T) {
	type testcase struct {
		s string
		n int64
	}
	testcases := []testcase{
		{"0", 0},
		{"1024", 1024},
		{"1KB", 1000},
		{"1 KB", 1000},
		{"1  KB", 1000},
		{"1KiB", 1024},
		{"1MB", 1_000_000},
		{"1MiB", 1_048_576},
		{"1GB", 1_000_000_000},
		{"1GiB", 1_073_741_824},
		{"2MiB", 2_097_152},
		{"-1", -1}, // might mean unlimited
	}
	for _, tc := range testcases {
		n, _ := limit.Int64(tc.s)
		if n != tc.n {
			t.Errorf("%s -> %d, expected %d", tc.s, n, tc.n)
		}
	}

	// Invalid returns 0, false
	testcases = []testcase{
		{"3.14", 0},  // decimal
		{"3,14", 0},  // euro style
		{"1/3", 0},   // fraction
		{"foo", 0},   // not a number
		{"", 0},      // empty string
		{"5 4", 0},   // two numbers
		{"4.5MB", 0}, // decimal
	}
	for _, tc := range testcases {
		n, ok := limit.Int64(tc.s)
		if ok {
			t.Errorf("%s not invalid", tc.s)
		}
		if n != tc.n {
			t.Errorf("%s -> %d, expected %d (invalid)", tc.s, n, tc.n)
		}
	}
}

type file struct {
	Limits limit.Set
}

func TestSet(t *testing.T) {
	bytes, err := os.ReadFile(filepath.Join(test.Dir, "config", "limits01.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var f file
	if err := yaml.Unmarshal(bytes, &f); err != nil {
		t.Fatal(err)
	}
	if n := f.Limits.Get(limit.BatchGetParallel); n != 16 {
		t.Errorf("got %d, expected 16", n)
	}
	if n := f.Limits.Get(limit.BatchWriteParallel); n != 4 {
		t.Errorf("got %d, expected 4", n)
	}

	// Not defined in file, so taken from Defaults
	if n := f.Limits.Get(limit.ScanSize); n != limit.Size_1MiB {
		t.Errorf("got %d, expected %d", n, limit.Size_1MiB)
	}

	// Verify invalid values are rejected
	bad := map[string]string{limit.BatchGetParallel: "9999999"}
	_, err = limit.Parse(bad)
	if err == nil {
		t.Errorf("%+v did not error, expected error", bad)
	}

	bad = map[string]string{limit.BatchGetParallel: "-1"}
	_, err = limit.Parse(bad)
	if err == nil {
		t.Errorf("%+v did not error, expected error", bad)
	}

	bad = map[string]string{limit.BatchGetParallel: "apple"}
	_, err = limit.Parse(bad)
	if err == nil {
		t.Errorf("%+v did not error, expected error", bad)
	}

	// Verify that an empty set works
	var empty limit.Set
	if n := empty.Get(limit.ScanSize); n != limit.Size_1MiB {
		t.Errorf("got %d, expected %d", n, limit.Size_1MiB)
	}
}

func TestFallback(t *testing.T) {
	bytes := []byte(`
limits:
  query-size: 20000
`)
	var sys file
	if err := yaml.Unmarshal(bytes, &sys); err != nil {
		t.Fatal(err)
	}
	limit.Sys = sys.Limits

	bytes = []byte(`
limits:
  scan-size: 30000
`)
	var tbl file
	if err := yaml.Unmarshal(bytes, &tbl); err != nil {
		t.Fatal(err)
	}

	// tbl sets ScanSize so it's value is used, but...
	if n := tbl.Limits.Get(limit.ScanSize); n != 30000 {
		t.Errorf("got %d, expected 99", n)
	}
	// tbl does not set QuerySize, so it falls back to sys, but...
	if n := tbl.Limits.Get(limit.QuerySize); n != 20000 {
		t.Errorf("got %d, expected 88", n)
	}
	// Neither set BatchWriteItems, so it falls back to defaults
	if n := tbl.Limits.Get(limit.BatchWriteItems); n != 25 {
		t.Errorf("got %d, expected 25", n)
	}
}
