// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package ddb_test

import (
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/go-test/deep"

	"github.com/mlrd-tech/mlrd/ddb"
	"github.com/mlrd-tech/mlrd/test"
)

func TestTranslateLegacyCond(t *testing.T) {
	testcases := []struct {
		ex     map[string]ddb.Expected
		condOp string
		// expect:
		names  map[string]string
		vals   ddb.Item
		output string
	}{
		{
			ex: map[string]ddb.Expected{
				"foo": {
					Exists: aws.Bool(false),
				},
			},
			output: "attribute_not_exists(foo)",
		},
		{
			ex: map[string]ddb.Expected{
				"foo": {
					Value: ddb.Value{ddb.S, "bar"},
				},
			},
			names:  map[string]string{},
			vals:   ddb.Item{":val1": {ddb.S, "bar"}},
			output: "foo = :val1",
		},
		{
			ex: map[string]ddb.Expected{
				"foo": {
					ComparisonOperator: "LT",
					AttributeValueList: []ddb.Value{
						{ddb.N, "100.25"},
					},
				},
			},
			names:  map[string]string{},
			vals:   ddb.Item{":val1": {ddb.N, "100.25"}},
			output: "foo < :val1",
		},
		{
			ex: map[string]ddb.Expected{
				"foo": {
					ComparisonOperator: "BETWEEN",
					AttributeValueList: []ddb.Value{
						{ddb.N, "0"},
						{ddb.N, "99"},
					},
				},
			},
			names: map[string]string{},
			vals: ddb.Item{
				":val1": {ddb.N, "0"},
				":val2": {ddb.N, "99"},
			},
			output: "foo between :val1 and :val2",
		},
		{
			ex: map[string]ddb.Expected{
				"foo": {
					ComparisonOperator: "IN",
					AttributeValueList: []ddb.Value{
						{ddb.S, "a"},
						{ddb.S, "b"},
						{ddb.S, "c"},
					},
				},
			},
			names: map[string]string{},
			vals: ddb.Item{
				":val1": {ddb.S, "a"},
				":val2": {ddb.S, "b"},
				":val3": {ddb.S, "c"},
			},
			output: "foo in (:val1, :val2, :val3)",
		},
	}
	for _, tc := range testcases {
		names := map[string]string{}
		vals := ddb.Item{}
		lc := ddb.LegacyCond{
			Expected:     tc.ex,
			CondOp:       tc.condOp,
			AttribNames:  names,
			AttribValues: vals,
		}
		got, err := lc.Translate()
		if err != nil {
			t.Error(err)
		}
		if got != tc.output {
			t.Errorf("got '%s', expected '%s'", got, tc.output)
		}
		if tc.names != nil {
			if diff := deep.Equal(names, tc.names); diff != nil {
				t.Error(diff)
			}
		}
		if tc.vals != nil {
			if diff := deep.Equal(vals, tc.vals); diff != nil {
				t.Error(diff)
			}
		}
	}
}

func TestTranslateLegacyCondError(t *testing.T) {
	testcases := []struct {
		ex     map[string]ddb.Expected
		condOp string
	}{
		{
			ex: map[string]ddb.Expected{
				"foo": {
					Exists: aws.Bool(false),
					Value:  ddb.Value{ddb.N, "1"},
				},
			},
		},
		{
			ex: map[string]ddb.Expected{
				"bar": {
					Exists: aws.Bool(true),
				},
			},
		},
	}
	for _, tc := range testcases {
		names := map[string]string{}
		vals := ddb.Item{}
		lc := ddb.LegacyCond{
			Expected:     tc.ex,
			CondOp:       tc.condOp,
			AttribNames:  names,
			AttribValues: vals,
		}
		_, err := lc.Translate()
		if err == nil {
			t.Errorf("%+v: no error, expected one", tc.ex)
		}
	}
}

func TestTranslateLegacyUpdate(t *testing.T) {
	testcases := []struct {
		name string
		lu   ddb.LegacyUpdate
		// expect:
		names  map[string]string
		vals   ddb.Item
		output string
	}{
		{
			name: "simple put",
			lu: ddb.LegacyUpdate{
				Actions: map[string]ddb.LegacyUpdateAction{
					"a1": {Action: "PUT", Value: ddb.Value{ddb.S, "foo"}},
				},
				AttribNames:  map[string]string{}, // ExpressionAttributeNames
				AttribValues: ddb.Item{},          // ExpressionAttributeValues
			},
			// expect:
			names: map[string]string{}, // ------ Names ^
			vals: ddb.Item{ // ------------------ Values ^
				":lv1": {ddb.S, "foo"},
			},
			output: "SET a1 = :lv1",
		},
		{
			name: "add",
			lu: ddb.LegacyUpdate{
				Actions: map[string]ddb.LegacyUpdateAction{
					"a2": {Action: "ADD", Value: ddb.Value{ddb.N, "3"}},
				},
				AttribNames:  map[string]string{},
				AttribValues: ddb.Item{},
			},
			// expect:
			names: map[string]string{},
			vals: ddb.Item{
				":lv1": {ddb.N, "3"},
			},
			output: "ADD a2 :lv1",
		},
		{
			// DELETE no value = remove the attribute
			name: "delete",
			lu: ddb.LegacyUpdate{
				Actions: map[string]ddb.LegacyUpdateAction{
					"a3": {Action: "DELETE"},
				},
				AttribNames:  map[string]string{},
				AttribValues: ddb.Item{},
			},
			// expect:
			names:  map[string]string{},
			vals:   ddb.Item{},
			output: "REMOVE a3",
		},
		{
			// DELETE with value = delete value from attribute (set)
			name: "delete",
			lu: ddb.LegacyUpdate{
				Actions: map[string]ddb.LegacyUpdateAction{
					"a4": {Action: "DELETE", Value: ddb.Value{ddb.SS, []string{"a"}}},
				},
				AttribNames:  map[string]string{},
				AttribValues: ddb.Item{},
			},
			// expect:
			names: map[string]string{},
			vals: ddb.Item{
				":lv1": {ddb.SS, []string{"a"}},
			},
			output: "DELETE a4 :lv1",
		},
	}

	for _, tc := range testcases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.lu.Translate()
			if err != nil {
				t.Error(err)
			}
			if got != tc.output {
				t.Errorf("got '%s', expected '%s'", got, tc.output)
			}
			if tc.names != nil {
				if diff := deep.Equal(tc.lu.AttribNames, tc.names); diff != nil {
					t.Error(diff)
				}
			}
			if tc.vals != nil {
				if diff := deep.Equal(tc.lu.AttribValues, tc.vals); diff != nil {
					t.Error(diff)
				}
			}
		})
	}
}

func TestTranslateProjection(t *testing.T) {
	none := map[string]string{}
	testcases := []struct {
		attribs []string
		// expect:
		p     string
		names map[string]string
	}{
		{
			attribs: []string{"a"},
			p:       "a",
			names:   none,
		},
		{
			attribs: []string{"a", "foo"},
			p:       "a,foo",
			names:   none,
		},
		{
			attribs: []string{"a", "Year"},
			p:       "a,#a1",
			names:   test.Alias("#a1", "Year"),
		},
		{
			attribs: []string{"year", "ok", "KEY"},
			p:       "#a1,ok,#a2",
			names:   test.Alias("#a1", "year", "#a2", "KEY"),
		},
		{
			attribs: []string{"mr.mr", "a-b", "what?"},
			p:       "#a1,#a2,#a3",
			names: test.Alias(
				"#a1", "mr.mr",
				"#a2", "a-b",
				"#a3", "what?",
			),
		},
	}
	for _, tc := range testcases {
		t.Run(strings.Join(tc.attribs, ", "), func(t *testing.T) {
			p := new(string)
			names := map[string]string{}
			err := ddb.ToProjectionExpression(tc.attribs, p, names)
			if err != nil {
				t.Error(err)
			}
			if *p != tc.p {
				t.Errorf("got '%s', expected '%s'", *p, tc.p)
			}
		})
	}
}
