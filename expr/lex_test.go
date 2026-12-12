// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package expr_test

import (
	"strings"
	"testing"

	"github.com/go-test/deep"

	"github.com/mlrd-tech/mlrd/expr"
	"github.com/mlrd-tech/mlrd/test"
)

type testcase struct {
	input  string
	expect []expr.Token
}

func TestUpdateMulti(t *testing.T) {
	tests := []testcase{
		{
			input: "SET Price = Price - :p REMOVE InStock",
			expect: []expr.Token{
				{expr.Verb, "SET"},
				{expr.Path, "Price"},
				{expr.Equal, "="},
				{expr.Path, "Price"},
				{expr.PlusMinus, "-"},
				{expr.Value, ":p"},
				{expr.Verb, "REMOVE"},
				{expr.Path, "InStock"},
			},
		},
		{
			input: "SET z = if_not_exists(z, if_not_exists(y, :v))",
			expect: []expr.Token{
				{expr.Verb, "SET"},
				{expr.Path, "z"},
				{expr.Equal, "="},
				{expr.Func, "if_not_exists"},
				{expr.Path, "z"},
				{expr.Func, "if_not_exists"},
				{expr.Path, "y"},
				{expr.Value, ":v"},
			},
		},
	}

	for _, tc := range tests {
		got, err := expr.Lex(tc.input)
		if err != nil {
			t.Error(tc.input, err)
		}
		if diff := deep.Equal(got, tc.expect); diff != nil {
			t.Errorf(tc.input, diff)
		}
	}
}

func TestUpdateSet(t *testing.T) {
	tests := []testcase{
		{
			input: "SET Title = :t",
			expect: []expr.Token{
				{expr.Verb, "SET"},
				{expr.Path, "Title"},
				{expr.Equal, "="},
				{expr.Value, ":t"},
			},
		},
		{
			input: "SET a = :a, b = :b",
			expect: []expr.Token{
				{expr.Verb, "SET"},
				{expr.Path, "a"},
				{expr.Equal, "="},
				{expr.Value, ":a"},
				{expr.Comma, ","},
				{expr.Path, "b"},
				{expr.Equal, "="},
				{expr.Value, ":b"},
			},
		},
		{
			input: "SET a = b + c",
			expect: []expr.Token{
				{expr.Verb, "SET"},
				{expr.Path, "a"},
				{expr.Equal, "="},
				{expr.Path, "b"},
				{expr.PlusMinus, "+"},
				{expr.Path, "c"},
			},
		},
		{
			input: "SET a=b+c",
			expect: []expr.Token{
				{expr.Verb, "SET"},
				{expr.Path, "a"},
				{expr.Equal, "="},
				{expr.Path, "b"},
				{expr.PlusMinus, "+"},
				{expr.Path, "c"},
			},
		},
		{
			input: "SET #r = if_not_exists(#r, :v)",
			expect: []expr.Token{
				{expr.Verb, "SET"},
				{expr.Path, "#r"},
				{expr.Equal, "="},
				{expr.Func, "if_not_exists"},
				{expr.Path, "#r"},
				{expr.Value, ":v"},
			},
		},
		{
			input: "SET ls = list_append(if_not_exists(ls, :empty), :v)",
			expect: []expr.Token{
				{expr.Verb, "SET"},
				{expr.Path, "ls"},
				{expr.Equal, "="},
				{expr.Func, "list_append"},
				{expr.Func, "if_not_exists"},
				{expr.Path, "ls"},
				{expr.Value, ":empty"},
				{expr.Value, ":v"},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.input, func(t *testing.T) {
			got, err := expr.Lex(tc.input)
			if err != nil {
				t.Error(tc.input, err)
			}
			if diff := deep.Equal(got, tc.expect); diff != nil {
				t.Error(tc.input, diff)
			}
		})
	}
}

func TestUpdateRemove(t *testing.T) {
	tests := []testcase{
		{
			input: "REMOVE a, b",
			expect: []expr.Token{
				{expr.Verb, "REMOVE"},
				{expr.Path, "a"},
				{expr.Comma, ","},
				{expr.Path, "b"},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.input, func(t *testing.T) {
			got, err := expr.Lex(tc.input)
			if err != nil {
				t.Error(tc.input, err)
			}
			if diff := deep.Equal(got, tc.expect); diff != nil {
				t.Error(tc.input, diff)
			}
		})
	}
}

func TestUpdateAdd(t *testing.T) {
	tests := []testcase{
		{
			input: "ADD clicks :n",
			expect: []expr.Token{
				{expr.Verb, "ADD"},
				{expr.Path, "clicks"},
				{expr.Value, ":n"},
			},
		},
		{
			input: "ADD a :a, b :b",
			expect: []expr.Token{
				{expr.Verb, "ADD"},
				{expr.Path, "a"},
				{expr.Value, ":a"},
				{expr.Comma, ","},
				{expr.Path, "b"},
				{expr.Value, ":b"},
			},
		},
	}
	for _, tc := range tests {
		got, err := expr.Lex(tc.input)
		if err != nil {
			t.Error(tc.input, err)
		}
		if diff := deep.Equal(got, tc.expect); diff != nil {
			t.Error(tc.input, diff)
		}
	}
}

func Test_Condition(t *testing.T) {
	tests := []testcase{
		{
			input: "size(Reviews) > :n",
			expect: []expr.Token{
				{expr.Func, "size"},
				{expr.Path, "Reviews"},
				{expr.Cmp, ">"},
				{expr.Value, ":n"},
			},
		},
		{
			input: "foo IN(:a)",
			expect: []expr.Token{
				{expr.Path, "foo"},
				{expr.In, "IN"},
				{expr.Value, ":a"},
			},
		},
		{
			input: "a IN (:v, :z)",
			expect: []expr.Token{
				{expr.Path, "a"},
				{expr.In, "IN"},
				{expr.Value, ":v"},
				{expr.Comma, ","},
				{expr.Value, ":z"},
			},
		},
		{
			input: "foo IN(:a,:b)",
			expect: []expr.Token{
				{expr.Path, "foo"},
				{expr.In, "IN"},
				{expr.Value, ":a"},
				{expr.Comma, ","},
				{expr.Value, ":b"},
			},
		},
		{
			input: "foo IN (:a, :b)",
			expect: []expr.Token{
				{expr.Path, "foo"},
				{expr.In, "IN"},
				{expr.Value, ":a"},
				{expr.Comma, ","},
				{expr.Value, ":b"},
			},
		},
		{
			input: "ts BETWEEN :now AND :then",
			expect: []expr.Token{
				{expr.Path, "ts"},
				{expr.Between, "BETWEEN"},
				{expr.Value, ":now"},
				{expr.And, "AND"},
				{expr.Value, ":then"},
			},
		},
		{
			input: "ts BETWEEN :now AND :then AND N=:n",
			expect: []expr.Token{
				{expr.Path, "ts"},
				{expr.Between, "BETWEEN"},
				{expr.Value, ":now"},
				{expr.And, "AND"},
				{expr.Value, ":then"},
				{expr.LogicalAnd, "AND"},
				{expr.Path, "N"},
				{expr.Equal, "="},
				{expr.Value, ":n"},
			},
		},
		{
			input: "a = b or foo = bar",
			expect: []expr.Token{
				{expr.Path, "a"},
				{expr.Equal, "="},
				{expr.Path, "b"},
				{expr.LogicalOr, "or"},
				{expr.Path, "foo"},
				{expr.Equal, "="},
				{expr.Path, "bar"},
			},
		},
		{
			input: "(a or b) and c",
			expect: []expr.Token{
				{expr.LeftParentheses, "("},
				{expr.Path, "a"},
				{expr.LogicalOr, "or"},
				{expr.Path, "b"},
				{expr.RightParentheses, ")"},
				{expr.LogicalAnd, "and"},
				{expr.Path, "c"},
			},
		},
		{
			// CRITICAL: group parentheses ( ) not collapsed! NOT negates
			// the whole expression, but in next case...
			input: "NOT (a or b) ",
			expect: []expr.Token{
				{expr.LogicalNot, "NOT"},
				{expr.LeftParentheses, "("},
				{expr.Path, "a"},
				{expr.LogicalOr, "or"},
				{expr.Path, "b"},
				{expr.RightParentheses, ")"},
			},
		},
		{
			// NOT only negates a and a is superfluously wrapped so it's
			// unwrapped--logic is unaffected. There's a related invalid
			// case, too: "NOT a (or b)"
			input: "NOT (a) or b",
			expect: []expr.Token{
				{expr.LogicalNot, "NOT"},
				{expr.Path, "a"},
				{expr.LogicalOr, "or"},
				{expr.Path, "b"},
			},
		},
		{
			input: "(attribute_exists(a))",
			expect: []expr.Token{
				{expr.LeftParentheses, "("},
				{expr.Func, "attribute_exists"},
				{expr.Path, "a"},
				{expr.RightParentheses, ")"},
			},
		},
		// --
		{
			input: "a IN (:b, :c) AND d=:e",
			expect: []expr.Token{
				{expr.Path, "a"},
				{expr.In, "IN"},
				{expr.Value, ":b"},
				{expr.Comma, ","},
				{expr.Value, ":c"},
				{expr.LogicalAnd, "AND"},
				{expr.Path, "d"},
				{expr.Equal, "="},
				{expr.Value, ":e"},
			},
		},
		{
			input: "(a IN (:b)) OR c = :d",
			expect: []expr.Token{
				{expr.LeftParentheses, "("},
				{expr.Path, "a"},
				{expr.In, "IN"},
				{expr.Value, ":b"},
				{expr.RightParentheses, ")"},
				{expr.LogicalOr, "OR"},
				{expr.Path, "c"},
				{expr.Equal, "="},
				{expr.Value, ":d"},
			},
		},
		{
			input: "a IN (:b) OR (c = :d)",
			expect: []expr.Token{
				{expr.Path, "a"},
				{expr.In, "IN"},
				{expr.Value, ":b"},
				{expr.LogicalOr, "OR"},
				{expr.LeftParentheses, "("},
				{expr.Path, "c"},
				{expr.Equal, "="},
				{expr.Value, ":d"},
				{expr.RightParentheses, ")"},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.input, func(t *testing.T) {
			got, err := expr.Lex(tc.input)
			if err != nil {
				t.Error(tc.input, err)
			}
			if diff := deep.Equal(got, tc.expect); diff != nil {
				t.Error(tc.input, diff)
			}
		})
	}
}

func TestFilter(t *testing.T) {
	tests := []testcase{
		{
			input: "PK = :PK and #name <> :name",
			expect: []expr.Token{
				{expr.Path, "PK"},
				{expr.Equal, "="},
				{expr.Value, ":PK"},
				{expr.LogicalAnd, "and"},
				{expr.Path, "#name"},
				{expr.NotEqual, "<>"},
				{expr.Value, ":name"},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.input, func(t *testing.T) {
			got, err := expr.Lex(tc.input)
			if err != nil {
				t.Error(tc.input, err)
			}
			if diff := deep.Equal(got, tc.expect); diff != nil {
				t.Error(tc.input, diff)
			}
		})
	}
}

func TestSpecial(t *testing.T) {
	tests := []testcase{
		{
			input:  "",
			expect: []expr.Token{},
		},
	}

	for _, tc := range tests {
		t.Run(tc.input, func(t *testing.T) {
			got, err := expr.Lex(tc.input)
			if err != nil {
				t.Errorf("%s: error: %s", tc.input, err)
			}
			if diff := deep.Equal(got, tc.expect); diff != nil {
				t.Errorf("%s: %v", tc.input, diff)
			}
		})
	}
}

func TestPath(t *testing.T) {
	tests := []testcase{
		{
			input: "A.B",
			expect: []expr.Token{
				{expr.Path, "A.B"},
			},
		},
		{
			input: "Foo[1] = :v",
			expect: []expr.Token{
				{expr.Path, "Foo[1]"},
				{expr.Equal, "="},
				{expr.Value, ":v"},
			},
		},
		{
			input: "#pr.#5star[1] = :v",
			expect: []expr.Token{
				{expr.Path, "#pr.#5star[1]"},
				{expr.Equal, "="},
				{expr.Value, ":v"},
			},
		},
		{
			input: "_Id",
			expect: []expr.Token{
				{expr.Path, "_Id"},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.input, func(t *testing.T) {
			got, err := expr.Lex(tc.input)
			if err != nil {
				t.Errorf("%s: error: %s", tc.input, err)
			}
			if diff := deep.Equal(got, tc.expect); diff != nil {
				t.Log(got)
				t.Errorf("%s: %v", tc.input, diff)
			}
		})
	}
}

func Test_Invalid(t *testing.T) {
	tests := []testcase{
		{
			// Path too deep: limit 32, x is 33rd
			input:  "p.p.p.p.p.p.p.p.p.p.p.p.p.p.p.p.p.p.p.p.p.p.p.p.p.p.p.p.p.p.p.p.x",
			expect: []expr.Token{},
		},
		{
			input: "a = ::v",
			expect: []expr.Token{
				{expr.Path, "a"},
				{expr.Equal, "="},
			},
		},
		{
			input: "a = :",
			expect: []expr.Token{
				{expr.Path, "a"},
				{expr.Equal, "="},
			},
		},
		{
			input: "a = ##b",
			expect: []expr.Token{
				{expr.Path, "a"},
				{expr.Equal, "="},
			},
		},
		{
			input: "a = #",
			expect: []expr.Token{
				{expr.Path, "a"},
				{expr.Equal, "="},
			},
		},
		{
			input: "a =",
			expect: []expr.Token{
				{expr.Path, "a"},
				{expr.Equal, "="},
			},
		},
		{
			input: "a = b AND c =",
			expect: []expr.Token{
				{expr.Path, "a"},
				{expr.Equal, "="},
				{expr.Path, "b"},
				{expr.LogicalAnd, "AND"},
				{expr.Path, "c"},
				{expr.Equal, "="},
			},
		},
		{
			input:  "1st",
			expect: []expr.Token{},
		},
		{
			input: "a BETWEEN",
			expect: []expr.Token{
				{expr.Path, "a"},
				{expr.Between, "BETWEEN"},
			},
		},
		{
			input: "a BETWEEN :v1",
			expect: []expr.Token{
				{expr.Path, "a"},
				{expr.Between, "BETWEEN"},
				{expr.Value, ":v1"},
			},
		},
		{
			input: "(a BETWEEN :v1) AND b",
			expect: []expr.Token{
				{expr.LeftParentheses, "("},
				{expr.Path, "a"},
				{expr.Between, "BETWEEN"},
				{expr.Value, ":v1"},
			},
		},
		{
			input: "a BETWEEN :v1 AND",
			expect: []expr.Token{
				{expr.Path, "a"},
				{expr.Between, "BETWEEN"},
				{expr.Value, ":v1"},
				{expr.And, "AND"},
			},
		},
		{
			input: "a IN ()",
			expect: []expr.Token{
				{expr.Path, "a"},
				{expr.In, "IN"},
			},
		},
		{
			input: "x IN (:a :b)",
			expect: []expr.Token{
				{expr.Path, "x"},
				{expr.In, "IN"},
				{expr.Value, ":a"},
			},
		},
		{
			input: "x IN (:a,,:b)",
			expect: []expr.Token{
				{expr.Path, "x"},
				{expr.In, "IN"},
				{expr.Value, ":a"},
				{expr.Comma, ","},
			},
		},
		{
			input: "x IN (:a, )",
			expect: []expr.Token{
				{expr.Path, "x"},
				{expr.In, "IN"},
				{expr.Value, ":a"},
				{expr.Comma, ","},
			},
		},
		{
			input: "x IN (:a",
			expect: []expr.Token{
				{expr.Path, "x"},
				{expr.In, "IN"},
				{expr.Value, ":a"},
			},
		},
		{
			input: "x IN (SET)",
			expect: []expr.Token{
				{expr.Path, "x"},
				{expr.In, "IN"},
			},
		},
		{
			input: "a AND AND b",
			expect: []expr.Token{
				{expr.Path, "a"},
				{expr.LogicalAnd, "AND"},
			},
		},
		{
			input: "a OR OR b",
			expect: []expr.Token{
				{expr.Path, "a"},
				{expr.LogicalOr, "OR"},
			},
		},
		{
			input: "a AND OR b",
			expect: []expr.Token{
				{expr.Path, "a"},
				{expr.LogicalAnd, "AND"},
			},
		},
		{
			input: "a AND OR b",
			expect: []expr.Token{
				{expr.Path, "a"},
				{expr.LogicalAnd, "AND"},
			},
		},
		{
			input: "a not = :v",
			expect: []expr.Token{
				{expr.Path, "a"},
			},
		},
		{
			input: "a = :v OR (",
			expect: []expr.Token{
				{expr.Path, "a"},
				{expr.Equal, "="},
				{expr.Value, ":v"},
				{expr.LogicalOr, "OR"},
				{expr.LeftParentheses, "("},
			},
		},
		{
			input: "a = :v OR ()",
			expect: []expr.Token{
				{expr.Path, "a"},
				{expr.Equal, "="},
				{expr.Value, ":v"},
				{expr.LogicalOr, "OR"},
				{expr.LeftParentheses, "("},
			},
		},
		{
			input: "ADD clicks x",
			expect: []expr.Token{
				{expr.Verb, "ADD"},
				{expr.Path, "clicks"},
			},
		},
		{
			input: "ADD :n clicks",
			expect: []expr.Token{
				{expr.Verb, "ADD"},
			},
		},
		{
			input: "ADD a :a, b b",
			expect: []expr.Token{
				{expr.Verb, "ADD"},
				{expr.Path, "a"},
				{expr.Value, ":a"},
				{expr.Comma, ","},
				{expr.Path, "b"},
			},
		},
		{
			input: "SET z = (:v) (:w)",
			expect: []expr.Token{
				{expr.Verb, "SET"},
				{expr.Path, "z"},
				{expr.Equal, "="},
				{expr.Value, ":v"},
			},
		},
		{ // unbalanced parens
			input: "(a or b)) and c",
			expect: []expr.Token{
				{expr.LeftParentheses, "("},
				{expr.Path, "a"},
				{expr.LogicalOr, "or"},
				{expr.Path, "b"},
				{expr.RightParentheses, ")"},
			},
		},
		{
			input: "a = b + + c",
			expect: []expr.Token{
				{expr.Path, "a"},
				{expr.Equal, "="},
				{expr.Path, "b"},
			},
		},
		{
			input: "a BETWEEN c b",
			expect: []expr.Token{
				{expr.Path, "a"},
				{expr.Between, "BETWEEN"},
				{expr.Path, "c"},
			},
		},
		{
			input: "a IN x (:v)",
			expect: []expr.Token{
				{expr.Path, "a"},
				{expr.In, "IN"},
			},
		},
		{
			input: "size x(a)",
			expect: []expr.Token{
				{expr.Func, "size"},
			},
		},
		{
			input: "contains(a :v)",
			expect: []expr.Token{
				{expr.Func, "contains"},
				{expr.Path, "a"},
			},
		},
		{
			input: "contains(a,, :v)",
			expect: []expr.Token{
				{expr.Func, "contains"},
				{expr.Path, "a"},
			},
		},
		{
			input: "contains(,a, :v)",
			expect: []expr.Token{
				{expr.Func, "contains"},
			},
		},
		{
			input: "NOT a (or b)",
			expect: []expr.Token{
				{expr.LogicalNot, "NOT"},
				{expr.Path, "a"},
			},
		},
		{
			input: "a = (b c)",
			expect: []expr.Token{
				{expr.Path, "a"},
				{expr.Equal, "="},
				{expr.LeftParentheses, "("},
				{expr.Path, "b"},
			},
		},
		{
			input: "SET a = :v REMOVE",
			expect: []expr.Token{
				{expr.Verb, "SET"},
				{expr.Path, "a"},
				{expr.Equal, "="},
				{expr.Value, ":v"},
				{expr.Verb, "REMOVE"},
			},
		},
		{
			input: "REMOVE p1 p2",
			expect: []expr.Token{
				{expr.Verb, "REMOVE"},
				{expr.Path, "p1"},
			},
		},
		{
			input: "ADD p :v1 :v2",
			expect: []expr.Token{
				{expr.Verb, "ADD"},
				{expr.Path, "p"},
				{expr.Value, ":v1"},
			},
		},
		{
			input: "a a = :v",
			expect: []expr.Token{
				{expr.Path, "a"},
			},
		},
		{
			input: "a = :v b",
			expect: []expr.Token{
				{expr.Path, "a"},
				{expr.Equal, "="},
				{expr.Value, ":v"},
			},
		},
		{
			input: "SET z = if_not_exists(z, :v) y",
			expect: []expr.Token{
				{expr.Verb, "SET"},
				{expr.Path, "z"},
				{expr.Equal, "="},
				{expr.Func, "if_not_exists"},
				{expr.Path, "z"},
				{expr.Value, ":v"},
			},
		},
		{
			input: "SET z = (:v) y",
			expect: []expr.Token{
				{expr.Verb, "SET"},
				{expr.Path, "z"},
				{expr.Equal, "="},
				{expr.Value, ":v"},
			},
		},
		{
			input: "size(l) :n",
			expect: []expr.Token{
				{expr.Func, "size"},
				{expr.Path, "l"},
			},
		},
		{
			input: "a IN (:v, :w) b",
			expect: []expr.Token{
				{expr.Path, "a"},
				{expr.In, "IN"},
				{expr.Value, ":v"},
				{expr.Comma, ","},
				{expr.Value, ":w"},
			},
		},
		{
			input: "a = (:v) b",
			expect: []expr.Token{
				{expr.Path, "a"},
				{expr.Equal, "="},
				{expr.Value, ":v"},
			},
		},
		{
			input: "a = :v, b = :v", // bad comma unless SET
			expect: []expr.Token{
				{expr.Path, "a"},
				{expr.Equal, "="},
				{expr.Value, ":v"},
				{expr.Comma, ","},
			},
		},
		{
			input: "a = b - :v", // can't +/- in a condition
			expect: []expr.Token{
				{expr.Path, "a"},
				{expr.Equal, "="},
				{expr.Path, "b"},
			},
		},
		{
			input: "SET c = c + :n + :n",
			expect: []expr.Token{
				{expr.Verb, "SET"},
				{expr.Path, "c"},
				{expr.Equal, "="},
				{expr.Path, "c"},
				{expr.PlusMinus, "+"},
				{expr.Value, ":n"},
			},
		},
		{
			input: "size(a) size(b)",
			expect: []expr.Token{
				{expr.Func, "size"},
				{expr.Path, "a"},
			},
		},
		{
			input: "a = :v NOT b = :v",
			expect: []expr.Token{
				{expr.Path, "a"},
				{expr.Equal, "="},
				{expr.Value, ":v"},
			},
		},
		{
			input: "a = :v (b = :v)",
			expect: []expr.Token{
				{expr.Path, "a"},
				{expr.Equal, "="},
				{expr.Value, ":v"},
			},
		},
		{
			input: "SET a = :b AND y = :w",
			expect: []expr.Token{
				{expr.Verb, "SET"},
				{expr.Path, "a"},
				{expr.Equal, "="},
				{expr.Value, ":b"},
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.input, func(t *testing.T) {
			got, err := expr.Lex(tc.input)
			if err == nil {
				t.Errorf("%s: no error, expected one", tc.input)
			} else {
				t.Logf("%s: error: %v", tc.input, err)
			}
			if diff := deep.Equal(got, tc.expect); diff != nil {
				t.Error(diff)
			}
		})
	}
}

func Test_Invalid_Projection(t *testing.T) {
	tests := []testcase{
		{input: ""},
		{input: ","},
		{input: ",,"},
		{input: "a,"},
		{input: "a,,b"},
		{input: ",a"},
		{input: "a, b c, d"},
	}
	for _, tc := range tests {
		t.Run(tc.input, func(t *testing.T) {
			got, err := expr.LexProjection(tc.input)
			if err == nil {
				t.Errorf("%s: no error, expected one", tc.input)
			} else {
				t.Logf("%s: error: %v", tc.input, err)
			}
			if diff := deep.Equal(got, tc.expect); diff != nil {
				t.Error(diff)
			}
		})
	}
}

func TestInvalidFunction(t *testing.T) {
	tests := []testcase{
		{
			input: "size(Reviews",
			expect: []expr.Token{
				{expr.Func, "size"},
				{expr.Path, "Reviews"},
			},
		},
		{
			input: "size Reviews",
			expect: []expr.Token{
				{expr.Func, "size"},
			},
		},
		{
			input: "size(Reviews, :v) > :n",
			expect: []expr.Token{
				{expr.Func, "size"},
				{expr.Path, "Reviews"},
			},
		},
		{
			input: "size(:v) > :n",
			expect: []expr.Token{
				{expr.Func, "size"},
			},
		},
		{
			input: "begins_with(Title, foo)",
			expect: []expr.Token{
				{expr.Func, "begins_with"},
				{expr.Path, "Title"},
			},
		},
		{
			input: "if_not_exists(foo, )",
			expect: []expr.Token{
				{expr.Func, "if_not_exists"},
				{expr.Path, "foo"},
			},
		},
		{
			input: "if_not_exists(path, SET)",
			expect: []expr.Token{
				{expr.Func, "if_not_exists"},
				{expr.Path, "path"},
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.input, func(t *testing.T) {
			got, err := expr.Lex(tc.input)
			if err == nil {
				t.Errorf("%s: no error, expected one", tc.input)
			} else {
				t.Logf("%s: error: %v", tc.input, err)
			}
			if diff := deep.Equal(got, tc.expect); diff != nil {
				t.Error(diff)
			}
		})
	}
}

func Test_Tokens(t *testing.T) {
	x := expr.Token{Type: expr.LogicalAnd}
	if x.Is(expr.LogicalAnd) == false {
		t.Errorf("Token.Is is broken")
	}
	if x.EOF() == true {
		t.Errorf("Token.EOF is broken")
	}
}

func Test_Types(t *testing.T) {
	for i := expr.Unknown; i <= expr.EOF; i++ {
		name := i.String()
		if name == "" {
			t.Errorf("token type %d has no name", i)
		}
	}
}

func Test_Path_Names(t *testing.T) {
	for _, s := range test.PathNameEscape {
		if strings.Contains(s[0], " ") {
			continue
		}
		shouldErr := s[0][0] > 127
		got, err := expr.Lex(s[0] + " = :v")
		if shouldErr {
			if err == nil {
				t.Errorf("no error on '%s', expected error", s[0])
			}
			continue
		} else {
			if err != nil {
				t.Error(err)
			}
		}
		expect := []expr.Token{
			{expr.Path, s[0]},
			{expr.Equal, "="},
			{expr.Value, ":v"},
		}
		if diff := deep.Equal(got, expect); diff != nil {
			t.Error(s[0], diff)
		}
	}
}

func Test_Nested_Operands(t *testing.T) {
	tests := []testcase{
		{
			input: "if_not_exists(a, list_append(b, :v))",
			expect: []expr.Token{
				{expr.Func, "if_not_exists"},
				{expr.Path, "a"},
				{expr.Func, "list_append"},
				{expr.Path, "b"},
				{expr.Value, ":v"},
			},
		},
		{
			input: "if_not_exists(foo, size(x))",
			expect: []expr.Token{
				{expr.Func, "if_not_exists"},
				{expr.Path, "foo"},
				{expr.Func, "size"},
				{expr.Path, "x"},
			},
		},
		{
			input: "s IN (size(p))",
			expect: []expr.Token{
				{expr.Path, "s"},
				{expr.In, "IN"},
				{expr.Func, "size"},
				{expr.Path, "p"},
			},
		},
		// These two should be the most deeply nested func calls possible:
		{
			input: "SET ls = list_append(list_append(:p, if_not_exists(ls, :e)), :s)",
			expect: []expr.Token{
				{expr.Verb, "SET"},
				{expr.Path, "ls"},
				{expr.Equal, "="},
				{expr.Func, "list_append"},
				{expr.Func, "list_append"},
				{expr.Value, ":p"},
				{expr.Func, "if_not_exists"},
				{expr.Path, "ls"},
				{expr.Value, ":e"},
				{expr.Value, ":s"},
			},
		},
		{
			input: "SET ta = if_not_exists(pa, if_not_exists(sa, if_not_exists(z, :d)))",
			expect: []expr.Token{
				{expr.Verb, "SET"},
				{expr.Path, "ta"},
				{expr.Equal, "="},
				{expr.Func, "if_not_exists"},
				{expr.Path, "pa"},
				{expr.Func, "if_not_exists"},
				{expr.Path, "sa"},
				{expr.Func, "if_not_exists"},
				{expr.Path, "z"},
				{expr.Value, ":d"},
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.input, func(t *testing.T) {
			got, err := expr.Lex(tc.input)
			if err != nil {
				t.Error(tc.input, err)
			}
			if diff := deep.Equal(got, tc.expect); diff != nil {
				t.Error(diff)
			}
		})
	}
}

func Test_Extra_Parens(t *testing.T) {
	tests := []testcase{
		{
			"(a) = (((:v)))",
			[]expr.Token{
				{expr.Path, "a"},
				{expr.Equal, "="},
				{expr.Value, ":v"},
			},
		},
		{
			"(a) = (:v)", // , (a) = :v, a = (:v)",
			[]expr.Token{
				{expr.Path, "a"},
				{expr.Equal, "="},
				{expr.Value, ":v"},
			},
		},
		{
			"(a or (b)) or (c)",
			[]expr.Token{
				{expr.LeftParentheses, "("},
				{expr.Path, "a"},
				{expr.LogicalOr, "or"},
				{expr.Path, "b"},
				{expr.RightParentheses, ")"},
				{expr.LogicalOr, "or"},
				{expr.Path, "c"},
			},
		},

		{
			"SET c = (c + :n)",
			[]expr.Token{
				{expr.Verb, "SET"},
				{expr.Path, "c"},
				{expr.Equal, "="},
				{expr.LeftParentheses, "("},
				{expr.Path, "c"},
				{expr.PlusMinus, "+"},
				{expr.Value, ":n"},
				{expr.RightParentheses, ")"},
			},
		},
		{
			"(a) IN (:v)",
			[]expr.Token{
				{expr.Path, "a"},
				{expr.In, "IN"},
				{expr.Value, ":v"},
			},
		},
		{
			"(a) IN ((:v))",
			[]expr.Token{
				{expr.Path, "a"},
				{expr.In, "IN"},
				{expr.Value, ":v"},
			},
		},
		{
			"(a) IN ((:v),:x)",
			[]expr.Token{
				{expr.Path, "a"},
				{expr.In, "IN"},
				{expr.Value, ":v"},
				{expr.Comma, ","},
				{expr.Value, ":x"},
			},
		},
		{
			"(a) BETWEEN (:v) AND (:v)",
			[]expr.Token{
				{expr.Path, "a"},
				{expr.Between, "BETWEEN"},
				{expr.Value, ":v"},
				{expr.And, "AND"},
				{expr.Value, ":v"},
			},
		},
		{
			"NOT ((a) = :v OR (b) = :v)",
			[]expr.Token{
				{expr.LogicalNot, "NOT"},
				{expr.LeftParentheses, "("},
				{expr.Path, "a"},
				{expr.Equal, "="},
				{expr.Value, ":v"},
				{expr.LogicalOr, "OR"},
				{expr.Path, "b"},
				{expr.Equal, "="},
				{expr.Value, ":v"},
				{expr.RightParentheses, ")"},
			},
		},
		{
			"((a = :v))",
			[]expr.Token{
				{expr.LeftParentheses, "("},
				{expr.LeftParentheses, "("},
				{expr.Path, "a"},
				{expr.Equal, "="},
				{expr.Value, ":v"},
				{expr.RightParentheses, ")"},
				{expr.RightParentheses, ")"},
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.input, func(t *testing.T) {
			got, err := expr.Lex(tc.input)
			if err != nil {
				t.Error(tc.input, err)
			}
			if diff := deep.Equal(got, tc.expect); diff != nil {
				t.Logf("got: %v", got)
				t.Error(diff)
			}
		})
	}
}
