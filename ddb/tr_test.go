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
		in     map[string]ddb.Expected
		condOp string
		out    ddb.LegacyCond
	}{
		{
			in: map[string]ddb.Expected{
				"foo": {
					Exists: aws.Bool(false),
				},
			},
			out: ddb.LegacyCond{
				ConditionExpression: "attribute_not_exists(foo)",
			},
		},
		{
			in: map[string]ddb.Expected{
				"foo": {
					Value: ddb.Value{ddb.S, "bar"},
				},
			},
			out: ddb.LegacyCond{
				ConditionExpression: "foo = :lc1",
				Values:              ddb.Item{":lc1": {ddb.S, "bar"}},
			},
		},
		{
			in: map[string]ddb.Expected{
				"foo": {
					ComparisonOperator: "LT",
					AttributeValueList: []ddb.Value{
						{ddb.N, "100.25"},
					},
				},
			},
			out: ddb.LegacyCond{
				ConditionExpression: "foo < :lc1",
				Values:              ddb.Item{":lc1": {ddb.N, "100.25"}},
			},
		},
		{
			in: map[string]ddb.Expected{
				"foo": {
					ComparisonOperator: "BETWEEN",
					AttributeValueList: []ddb.Value{
						{ddb.N, "0"},
						{ddb.N, "99"},
					},
				},
			},
			out: ddb.LegacyCond{
				ConditionExpression: "foo between :lc1 and :lc2",
				Values: ddb.Item{
					":lc1": {ddb.N, "0"},
					":lc2": {ddb.N, "99"},
				},
			},
		},
		{
			in: map[string]ddb.Expected{
				"foo": {
					ComparisonOperator: "IN",
					AttributeValueList: []ddb.Value{
						{ddb.S, "a"},
						{ddb.S, "b"},
						{ddb.S, "c"},
					},
				},
			},
			out: ddb.LegacyCond{
				ConditionExpression: "foo in (:lc1, :lc2, :lc3)",
				Values: ddb.Item{
					":lc1": {ddb.S, "a"},
					":lc2": {ddb.S, "b"},
					":lc3": {ddb.S, "c"},
				},
			},
		},
	}
	d := deep.Testing(t)
	for _, tc := range testcases {
		t.Run(tc.out.ConditionExpression, func(t *testing.T) {
			lc := ddb.LegacyCond{
				Expected: tc.in,
				CondOp:   tc.condOp,
			}
			err := lc.Translate()
			test.Nil(t, err)
			d.Equal(lc, tc.out)
		})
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
			Expected: tc.ex,
			CondOp:   tc.condOp,
			Names:    names,
			Values:   vals,
		}
		err := lc.Translate()
		if err == nil {
			t.Errorf("%+v: no error, expected one", tc.ex)
		}
	}
}

func TestTranslateLegacyUpdate(t *testing.T) {
	testcases := []struct {
		name string
		in   ddb.LegacyUpdate
		out  ddb.LegacyUpdate
	}{
		{
			name: "simple put",
			in: ddb.LegacyUpdate{
				Actions: map[string]ddb.LegacyUpdateAction{
					"a1": {Action: "PUT", Value: ddb.Value{ddb.S, "foo"}},
				},
			},
			out: ddb.LegacyUpdate{
				UpdateExpression: "SET a1=:lu1 ", // trailing space is literal
				Values: ddb.Item{
					":lu1": {ddb.S, "foo"},
				},
			},
		},
		{
			name: "double put",
			in: ddb.LegacyUpdate{
				Actions: map[string]ddb.LegacyUpdateAction{
					"a1": {Action: "PUT", Value: ddb.Value{ddb.S, "foo"}},
					"a2": {Action: "PUT", Value: ddb.Value{ddb.S, "bar"}},
				},
			},
			out: ddb.LegacyUpdate{
				UpdateExpression: "SET a1=:lu1, a2=:lu2 ",
				Values: ddb.Item{
					":lu1": {ddb.S, "foo"},
					":lu2": {ddb.S, "bar"},
				},
			},
		},
		{
			name: "alias name",
			in: ddb.LegacyUpdate{
				Actions: map[string]ddb.LegacyUpdateAction{
					"Year": {Action: "PUT", Value: ddb.Value{ddb.N, "2012"}},
				},
			},
			out: ddb.LegacyUpdate{
				UpdateExpression: "SET #lu1=:lu1 ",
				Names:            test.Alias("#lu1", "Year"),
				Values:           ddb.Item{":lu1": {ddb.N, "2012"}},
			},
		},

		{
			name: "add",
			in: ddb.LegacyUpdate{
				Actions: map[string]ddb.LegacyUpdateAction{
					"a2": {Action: "ADD", Value: ddb.Value{ddb.N, "3"}},
				},
			},
			out: ddb.LegacyUpdate{
				UpdateExpression: "ADD a2 :lu1 ",
				Values: ddb.Item{
					":lu1": {ddb.N, "3"},
				},
			},
		},
		{
			// DELETE no value = remove the attribute
			name: "delete attrib",
			in: ddb.LegacyUpdate{
				Actions: map[string]ddb.LegacyUpdateAction{
					"a3": {Action: "DELETE"},
				},
			},
			out: ddb.LegacyUpdate{
				UpdateExpression: "REMOVE a3",
			},
		},
		{
			// DELETE with value = delete value from attribute (set)
			name: "delete set value",
			in: ddb.LegacyUpdate{
				Actions: map[string]ddb.LegacyUpdateAction{
					"a4": {Action: "DELETE", Value: ddb.Value{ddb.SS, []string{"a"}}},
				},
			},
			out: ddb.LegacyUpdate{
				UpdateExpression: "DELETE a4 :lu1 ",
				Values: ddb.Item{
					":lu1": {ddb.SS, []string{"a"}},
				},
			},
		},
		{
			name: "all four",
			in: ddb.LegacyUpdate{
				Actions: map[string]ddb.LegacyUpdateAction{
					"a1": {Action: "PUT", Value: ddb.Value{ddb.N, "1"}},
					"a2": {Action: "ADD", Value: ddb.Value{ddb.N, "2"}},
					"a3": {Action: "DELETE", Value: ddb.Value{ddb.N, "3"}},
					"a4": {Action: "DELETE"}, // remove attrib
				},
			},
			out: ddb.LegacyUpdate{
				UpdateExpression: "SET a1=:lu1 ADD a2 :lu2 DELETE a3 :lu3 REMOVE a4",
				Values: ddb.Item{
					":lu1": {ddb.N, "1"},
					":lu2": {ddb.N, "2"},
					":lu3": {ddb.N, "3"},
				},
			},
		},
	}
	d := deep.Testing(t)
	for _, tc := range testcases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.in.Translate()
			test.Nil(t, err)
			d.Equal(tc.in, tc.out)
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
