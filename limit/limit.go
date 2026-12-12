// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

// Package limit provides configurable limits that default to DDB limits.
package limit

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

type Limit struct {
	Min     int64
	Max     int64
	Default int64
}

const (
	Size_16KiB = 16 * 1024
	Size_1MiB  = 1024 * 1024
	Size_16MiB = 16 * Size_1MiB
	Size_32MiB = 32 * Size_1MiB
	Size_64MiB = 64 * Size_1MiB
)

const (
	RequestSize        = "request-size"
	BatchGetItems      = "batch-get-items"
	BatchGetSize       = "batch-get-size"
	BatchGetParallel   = "batch-get-parallel"
	BatchWriteItems    = "batch-write-items"
	BatchWriteSize     = "batch-write-size"
	BatchWriteParallel = "batch-write-parallel"
	ScanSize           = "scan-size"
	ScanLimitMax       = "scan-limit-max"
	QuerySize          = "query-size"
	QueryLimitMax      = "query-limit-max"
)

var Defaults = map[string]Limit{
	RequestSize:        {Size_16KiB, Size_64MiB, Size_16MiB}, // make sure it's >= other sizes
	BatchGetItems:      {1, 1000, 100},
	BatchGetSize:       {Size_16KiB, Size_16MiB, Size_16MiB},
	BatchGetParallel:   {0, 100, 2},
	BatchWriteItems:    {1, 250, 25},
	BatchWriteSize:     {Size_16KiB, Size_16MiB, Size_16MiB},
	BatchWriteParallel: {0, 100, 2},
	ScanSize:           {Size_16KiB, Size_16MiB, Size_1MiB},
	ScanLimitMax:       {1, 1_000_000, 100_000},
	QuerySize:          {Size_16KiB, Size_16MiB, Size_1MiB},
	QueryLimitMax:      {1, 1_000_000, 100_000},
}

type Set map[string]int64

var Sys Set

func (s Set) Get(limit string) int64 {
	n, ok := s[limit]
	if !ok {
		sys, ok := Sys[limit]
		if !ok {
			d, ok := Defaults[limit]
			if !ok {
				panic("unknown limit: " + limit)
			}
			return d.Default
		}
		return sys
	}
	return n
}

func (s Set) Int(limit string) int {
	return int(s.Get(limit))
}

func (s *Set) UnmarshalYAML(y *yaml.Node) error {
	var kv map[string]string
	if err := y.Decode(&kv); err != nil {
		return err
	}
	if len(*s) == 0 {
		*s = map[string]int64{}
	}
	var err error
	*s, err = Parse(kv)
	return err
}

func Parse(kv map[string]string) (Set, error) {
	s := Set{}
	for k, v := range kv {
		d, ok := Defaults[k]
		if !ok {
			return nil, fmt.Errorf("unknown limit: %s", k)
		}
		n, ok := Int64(v)
		if !ok {
			return nil, fmt.Errorf("cannot parse value for limit %s: %s", k, v)
		}
		if n < d.Min {
			return nil, fmt.Errorf("limit %s %d < minimum %d", k, n, d.Min)
		}
		if n > d.Max {
			return nil, fmt.Errorf("limit %s %d > maximum %d", k, n, d.Max)
		}
		s[k] = n
	}
	return s, nil
}

func (s *Set) JSONUnmarshal(b []byte) error {
	return nil
}

var numPattern = regexp.MustCompile(`^(\d+)\s*(\w{1,3})$`)

func Int64(s string) (int64, bool) {
	n, err := strconv.ParseInt(s, 10, 64)
	if err == nil {
		return n, true
	}
	s = strings.ReplaceAll(s, " ", "")
	if !numPattern.MatchString(s) {
		return 0, false
	}
	p := numPattern.FindStringSubmatch(s)
	if len(p) != 3 { // [1MB 1 MB]
		return 0, false
	}

	n, err = strconv.ParseInt(p[1], 10, 64)
	if err != nil { // shouldn't happen
		return 0, false
	}
	mul := int64(1)
	switch p[2] {
	case "KB":
		mul = 1000
	case "KiB":
		mul = 1024
	case "MB":
		mul = 1_000_000
	case "MiB":
		mul = 1_048_576
	case "GB":
		mul = 1_000_000_000
	case "GiB":
		mul = 1_073_741_824
	default:
		return 0, false // bad suffix
	}
	return n * mul, true
}
