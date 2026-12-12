// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package ddb_test

import (
	"testing"

	"github.com/go-test/deep"
	"github.com/mlrd-tech/mlrd/ddb"
	"github.com/mlrd-tech/mlrd/test"
)

func Test_ValidTableName(t *testing.T) {
	type testCase struct {
		s     string
		valid bool
	}
	testCases := []testCase{
		{"a", false},  // < 3 chars
		{"ab", false}, // < 3 chars
		{"abc", true},
		{"a bc", false}, // no spaces
		{"a.bc", true},
		{"`foo`", false}, // no backticks
		{"🦃🦃🦃", false},   // no turkeys
	}
	for _, tc := range testCases {
		valid := ddb.ValidTableName(tc.s)
		if valid != tc.valid {
			t.Errorf("%s: valid got %t, expected %t", tc.s, valid, tc.valid)
		}
	}
}

func Test_ParseKey(t *testing.T) {
	type testCase struct {
		s       string
		keyType ddb.Code
		keyName string
		valid   bool
	}
	testCases := []testCase{
		{"S,Title", ddb.S, "Title", true},
		{"S,Title,Author", ddb.S, "Title,Author", true},
		{"N,foo-bar", ddb.N, "foo-bar", true},
		{"S,it's ok", ddb.S, "it's ok", true},
		{"S,not.ideal", ddb.S, "not.ideal", true},

		{"", ddb.ZERO, "", false},
		{"S", ddb.ZERO, "", false},
		{"S,", ddb.ZERO, "", false},
		{"Title,S", ddb.ZERO, "", false},
		{"M,nah", ddb.ZERO, "", false},
	}
	for _, tc := range testCases {
		gotKeyType, gotKeyName, err := ddb.ParseKey(tc.s)
		if tc.valid {
			if err != nil {
				t.Error(tc.s, err)
			}
		} else {
			if err == nil {
				t.Errorf("%s: no error, expected error", tc.s)
			}
		}
		if gotKeyType != tc.keyType {
			t.Errorf("%s: got key type, expected %s", gotKeyType, tc.keyType)
		}
		if gotKeyName != tc.keyName {
			t.Errorf("%s: got key name, expected %s", gotKeyName, tc.keyName)
		}
	}
}

func Test_Indexes(t *testing.T) {
	pri := &ddb.Index{
		PartitionKey: "S,foo",
		SortKey:      "N,bar",
	}
	expect := &ddb.Index{
		PartitionKey: "S,foo",
		SortKey:      "N,bar",
		PkName:       "foo",
		PkCode:       ddb.S,
		SkName:       "bar",
		SkCode:       ddb.N,
	}
	test.Nil(t, pri.Parse("", nil))
	if diff := deep.Equal(pri, expect); diff != nil {
		t.Error(diff)
	}
}
