// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package util_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/mlrd-tech/mlrd/util"
	"gopkg.in/yaml.v3"
)

func TestDuration(t *testing.T) {
	type config struct {
		Freq util.Duration
	}
	var c config
	bytes := []byte(`freq: 7s`)
	if err := yaml.Unmarshal(bytes, &c); err != nil {
		t.Fatal(err)
	}
	if c.Freq.S != "7s" {
		t.Errorf("got string '%s', expected '7s'", c.Freq.S)
	}
	if c.Freq.D != 7*time.Second {
		t.Errorf("got time.Duration %d, expected %d", c.Freq.D, 7*time.Second)
	}
}

func TestHiddenString(t *testing.T) {
	type testCase struct {
		s string
		j string
		y string
	}
	testCases := []testCase{
		{s: "", j: `""`, y: "\"\"\n"},
		{s: "foo", j: `""`, y: "\"\"\n"},
		{s: "${foo}", j: `"${foo}"`, y: "${foo}\n"},
	}
	for _, c := range testCases {
		s := util.HiddenString(c.s)
		gotBytes, err := json.Marshal(s)
		if err != nil {
			t.Error(c.s, err)
		}
		if string(gotBytes) != c.j {
			t.Error(c.s, "json got", string(gotBytes), "execpted", c.j)
		}

		gotBytes, err = yaml.Marshal(s)
		if err != nil {
			t.Error(c.s, err)
		}
		if string(gotBytes) != c.y {
			t.Error(c.s, "yaml got", string(gotBytes), "execpted", c.y)
		}
	}
}
