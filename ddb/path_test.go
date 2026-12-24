// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package ddb_test

import (
	"testing"

	"github.com/mlrd-tech/mlrd/ddb"
	"github.com/mlrd-tech/mlrd/test"
)

func Test_Path_Validation(t *testing.T) {
	nv := test.MockAliases{
		Attribs: test.Alias(
			"#b", "b",
			"#b_q", "b.q",
			"#i", "[0]",
		),
	}

	testCases := []struct {
		e     string
		valid bool
	}{
		// -- Valid --
		{"a.b, b.c", true},
		{"a.b, a.c", true},
		{"s[0]", true},
		{"s[0], s[1]", true},
		{"x[1], x[2][0]", true},
		{"b.q, #b_q", true}, // 1st is 2 segments, 2nd is 1 segment (literal dot in attribute name)

		// -- Invalid --
		{"b, b", false},           // duplicate paths
		{"b, #b", false},          // ... with alias
		{"a, b, b.x", false},      // b/b.x overlap
		{"a, #b, b.x", false},     // ... with alias
		{"a.b, a[0]", false},      // 1st is map, 2nd is list
		{"x[1], x[1][0]", false},  // list overlap
		{"x[1], x[01]", false},    // dupe once 01 -> 1
		{"a.#i.x, a[0].y", false}, // a.#i->M, a[0]->L
		{"x[1]]", false},          // trailing ]
		{"a[1]]0]", false},        // 2nd ] supposed to be [
		{"a[1][]", false},         // empty []
		{"a[0]b]", false},         // a[0] ok but what b] is wrong
	}
	for _, tc := range testCases {
		t.Run(tc.e, func(t *testing.T) {
			_, _, err := ddb.NewProjection(&tc.e, nil, nv)
			t.Log(err)
			if tc.valid && err != nil {
				t.Error(err)
			} else if !tc.valid && err == nil {
				t.Error("no error")
			}
		})
	}
}
