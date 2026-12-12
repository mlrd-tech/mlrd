// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package ddb_test

import (
	"maps"
	"slices"
	"testing"

	"github.com/go-test/deep"

	"github.com/mlrd-tech/mlrd/ddb"
	"github.com/mlrd-tech/mlrd/expr"
	"github.com/mlrd-tech/mlrd/test"
)

var nv = test.MockAliases{
	Attribs: map[string]string{
		"#f":  "foo",
		"#b":  "bar",
		"#a":  "Artist",
		"#d1": "a.b",
		"#d2": "a..b",
	},
	Values: ddb.Item{
		":a": ddb.Value{ddb.S, "a"},
		":v": ddb.Value{ddb.S, "v"},
	},
}

func TestPath_ParsePath(t *testing.T) {
	type testcase struct {
		p        string
		segments []ddb.Segment
		jp       string
		prefix   string
	}
	testcases := []testcase{
		{
			"foo",
			[]ddb.Segment{{Value: "foo"}},
			`$."foo"`,
			`$."foo"`,
		},
		{
			"#b",
			[]ddb.Segment{{Value: "bar"}},
			`$."bar"`,
			`$."bar"`,
		},
		{
			"foo.bar",
			[]ddb.Segment{{Value: "foo"}, {Value: "bar"}},
			`$."foo".M."bar"`,
			`$."foo".M`,
		},
		{
			"n[4]",
			[]ddb.Segment{{Value: "n"}, {Value: "[4]", Index: 4, List: true}},
			`$."n".L[4]`,
			`$."n".L`,
		},
		{
			"n[04]",
			[]ddb.Segment{{Value: "n"}, {Value: "[4]", Index: 4, List: true}},
			`$."n".L[4]`,
			`$."n".L`,
		},
		{
			"foo[0].bar",
			[]ddb.Segment{{Value: "foo"}, {Value: "[0]", Index: 0, List: true}, {Value: "bar"}},
			`$."foo".L[0].M."bar"`,
			`$."foo".L[0].M`,
		},
		{
			"foo[1][2].bar",
			[]ddb.Segment{{Value: "foo"}, {Value: "[1]", Index: 1, List: true}, {Value: "[2]", Index: 2, List: true}, {Value: "bar"}},
			`$."foo".L[1].L[2].M."bar"`,
			`$."foo".L[1].L[2].M`,
		},
		{
			"#f.bar",
			[]ddb.Segment{{Value: "foo"}, {Value: "bar"}},
			`$."foo".M."bar"`,
			`$."foo".M`,
		},
		{
			"foo.#b",
			[]ddb.Segment{{Value: "foo"}, {Value: "bar"}},
			`$."foo".M."bar"`,
			`$."foo".M`,
		},
		{
			"#f.#b",
			[]ddb.Segment{{Value: "foo"}, {Value: "bar"}},
			`$."foo".M."bar"`,
			`$."foo".M`,
		},
		{
			"#f[9].#b[8]",
			[]ddb.Segment{{Value: "foo"}, {Value: "[9]", Index: 9, List: true}, {Value: "bar"}, {Value: "[8]", Index: 8, List: true}},
			`$."foo".L[9].M."bar".L[8]`,
			`$."foo".L[9].M."bar".L`,
		},
		{
			"#d1",
			[]ddb.Segment{{Value: "a.b"}},
			`$."a.b"`,
			`$."a.b"`,
		},
		{
			"#d2",
			[]ddb.Segment{{Value: "a..b"}},
			`$."a..b"`,
			`$."a..b"`,
		},
	}
	for _, tc := range testcases {
		t.Run(tc.p, func(t *testing.T) {
			tokens, err := expr.Lex(tc.p)
			if err != nil {
				t.Error(err)
			}
			pm, _, err := ddb.ValidateExpr(tokens, nv)
			if err != nil {
				t.Error(err)
			}
			path, ok := pm[tc.p]
			if !ok {
				t.Fatalf("no path map entry")
			}
			if diff := deep.Equal(path.Segments, tc.segments); diff != nil {
				t.Error(diff)
			}
			gotjp := path.JSON()
			if gotjp != tc.jp {
				t.Errorf("json path: got '%s', expected '%s'", gotjp, tc.jp)
			}
			gotprefix := path.Prefix()
			if gotprefix != tc.prefix {
				t.Errorf("prefix: got '%s', expected '%s'", gotprefix, tc.prefix)
			}
		})
	}
}

func TestPath_ListValue(t *testing.T) {
	/*
		list[0]
		list[1][2]
		list[1][0]
		list[1][1]
		list[1][3][0]
		list[1][3][1]
		list[5]
	*/
	p := "a[5],a[1][0],a[1][1],a[1][3][0],a[1][3][1],a[0],a[1][2]"

	tokens, err := expr.LexProjection(p)
	if err != nil {
		t.Error(err)
	}
	_, gotLm, err := ddb.ValidateExpr(tokens, nv)
	if err != nil {
		t.Error(err)
	}

	expectLm := map[string]ddb.ListValueMap{
		`."a"`: {
			0: &ddb.ListValue{Index: 0},
			1: &ddb.ListValue{
				Index: 1,
				Sublist: ddb.ListValueMap{
					0: {Index: 0},
					1: {Index: 1},
					2: {Index: 2},
					3: {
						Index: 3,
						Sublist: ddb.ListValueMap{
							0: {Index: 0},
							1: {Index: 1},
						},
					},
				},
			},
			5: &ddb.ListValue{
				Index: 2, // 5 in source but 2 in projection
			},
		},
	}
	if diff := deep.Equal(gotLm, expectLm); diff != nil {
		test.Dump(t, "", gotLm)
		t.Error(diff)
	}

	// Prefix uniqueness
	testCases := []struct {
		p   string
		seg []string
	}{
		{
			"a[0], a[1]",
			[]string{`."a"`},
		},
		{
			"a[0][0], a[1][0]",
			[]string{`."a"`},
		},
		{
			"a[0].b[0], a[1].b[0]",
			[]string{`."a"`, `."a"_[0]."b"`, `."a"_[1]."b"`},
		},
		{
			"a[0].b[0], ab[0]",
			[]string{`."a"`, `."a"_[0]."b"`, `."ab"`},
		},
	}
	for _, tc := range testCases {
		t.Run(tc.p, func(t *testing.T) {
			tokens, err = expr.LexProjection(tc.p)
			if err != nil {
				t.Error(tc.p, err)
			}
			_, gotLm, err = ddb.ValidateExpr(tokens, nv)
			if err != nil {
				t.Error(tc.p, err)
			}
			gotSegments := slices.Sorted(maps.Keys(gotLm))
			if diff := deep.Equal(gotSegments, tc.seg); diff != nil {
				t.Error(tc.p, diff)
			}
		})
	}
}

func Test_Missing(t *testing.T) {
	missing := []string{
		"#x",           // not alias for #x
		"SET foo = :q", // no value for :v
		"foo[1",        // missing closing ]
		"foo[a]",       // a not a number
		"foo[]",        // no index number
	}
	for _, tc := range missing {
		t.Run(tc, func(t *testing.T) {
			tokens, err := expr.Lex(tc)
			if err != nil {
				t.Fatal(err)
			}
			_, _, err = ddb.ValidateExpr(tokens, nv)
			if err == nil {
				t.Errorf("no error, expected one due to missing alias")
			}
		})
	}
}

func Test_RowCond(t *testing.T) {
	type rneTest struct {
		e     string
		row   bool
		rne   bool
		other bool
	}
	testCases := []rneTest{
		{
			"attribute_exists(pk)",
			true, false, false,
		},
		{
			"attribute_exists(pk) AND attribute_exists(sk)",
			true, false, false,
		},
		{
			"(attribute_exists(pk) AND attribute_exists(sk))",
			true, false, false,
		},
		{
			"attribute_exists(pk) or attribute_exists(sk)",
			true, false, false,
		},

		{
			"attribute_exists(sk)", // not canonical but it works
			true, false, false,
		},
		{
			"attribute_exists(pk) AND foo=:bar",
			true, false, true,
		},
		{
			"foo = :bar",
			false, false, true,
		},
		{
			"ver = :bar AND attribute_exists(pk)",
			true, false, true,
		},
	}
	nv := test.MockAliases{
		Attribs: map[string]string{
			"#a": "Aname",
			"#b": "Bname",
		},
		Values: ddb.Item{
			":bar": ddb.Value{ddb.S, "bar"},
		},
	}

	for _, tc := range testCases {
		cond, err := ddb.NewCondition(tc.e, ddb.LegacyCond{}, nv, "pk", "sk")
		if err != nil {
			t.Fatalf("[%s] %s", tc.e, err)
		}
		row := cond.RowExists
		rne := cond.RowNotExists
		other := cond.Other
		if row != tc.row {
			t.Errorf("%s: RowExists %t, expected %t", tc.e, row, tc.row)
		}
		if rne != tc.rne {
			t.Errorf("%s: RowNotExists %t, expected %t", tc.e, rne, tc.rne)
		}
		if other != tc.other {
			t.Errorf("%s: Other %t, expected %t", tc.e, other, tc.other)
		}
	}
}

func Test_JSON_Quoting_Escaping(t *testing.T) {
	attribs := map[string]string{}
	nv := test.MockAliases{
		Attribs: attribs,
		Values:  ddb.Item{":v": ddb.Value{ddb.S, "bar"}},
	}
	for _, s := range test.PathNameEscape {
		attribs["#a"] = s[0]
		e, err := ddb.NewCondition("#a = :v", ddb.LegacyCond{}, nv, "", "")
		if err != nil {
			t.Fatal(err)
		}
		pm := e.Paths["#a"]
		jp := pm.JSON()
		if jp != s[1] {
			t.Errorf("got %s, expected %s", jp, s[1])
		}
	}
}

var nvKey = test.MockAliases{
	Attribs: map[string]string{
		"#a": "aaa",
		"#b": "bbb",
	},
	Values: ddb.Item{
		":v": {ddb.S, "foo"},
		":n": {ddb.N, "1"},
		":a": {ddb.N, "1"},
		":b": {ddb.N, "1"},
	},
}

func Test_KeyCond(t *testing.T) {
	idx := &ddb.Index{
		PartitionKey: "S,pk",
		SortKey:      "N,sk",
	}
	test.Nil(t, idx.Parse("", nil))

	t.Run("valid", func(t *testing.T) {
		tests := []string{
			"pk = :v",
			"pk = :v AND sk = :n",
			"sk = :n AND pk = :v", // pk as 2nd cond
			"pk = :v AND sk < :n",
			"pk = :v AND sk > :n",
			"pk = :v AND sk <= :n",
			"pk = :v AND sk >= :n",
			"(pk = :v)",
			"((pk = :v))",
			"(pk = :v AND sk >= :n)",
			"(pk = :v) AND (sk >= :n)",
			"pk = :v AND sk BETWEEN :a AND :b",
			"pk = :v AND begins_with(sk, :n)",
			"begins_with(sk, :n) AND pk = :v",
			":v = pk",
			":n = sk AND :v = pk",
			"pk=:v AND sk BETWEEN #a AND #b",
		}
		for _, test := range tests {
			e, err := ddb.NewKeyCondition(test, idx, ddb.LegacyCond{}, nvKey)
			if err != nil {
				t.Error(test, "error:", err)
			}
			if e == nil {
				t.Error(test, "got nil *Expr")
			}
		}
	})

	t.Run("invalid", func(t *testing.T) {
		tests := []string{
			"pk",                           // not complete
			"pk > :v",                      // pk must be = val
			"pk >= :v",                     // pk must be = val
			"pk <> :v",                     // pk must be = val
			"not pk = :v",                  // NOT not valid
			"pk = :v AND NOT sk = :v",      // NOT not valid
			"sk = :v",                      // no pk and wrong sk val type
			"sk = :n AND sk = :n",          // no pk and sk twice
			"pk = :v AND pk = :v",          // pk twice
			"pk = :v OR sk = :n",           // OR not valid
			"pk = :v AND sk <> :n",         // <> not valid
			"foo = :v",                     // foo not pk or sk
			"pk = :v AND foo = :v",         // foo not pk or sk
			"pk = bar",                     // bar is path; must be value
			"pk = #bar",                    // bar is path; must be value
			"begins_with(pk, :v)",          // begins_with only with sk
			"pk = :v AND contains(sk, :n)", // only allowed func is begins_with
			"foo = :v",                     // non-key attrib
			"pk = :n",                      // wrong pk value type
			"pk = :v and sk = :v",          // wrong sk value type
		}
		for _, test := range tests {
			e, err := ddb.NewKeyCondition(test, idx, ddb.LegacyCond{}, nvKey)
			if err == nil {
				t.Error(test, "no error, expected one")
			}
			if e != nil {
				t.Error(test, "got *Expr, expected nil")
			}
		}
	})
}

func Test_UpdateExpr_Valid(t *testing.T) {
	tests := []string{
		"SET z = if_not_exists(z, if_not_exists(y, :v))",
	}
	for _, s := range tests {
		t.Run(s, func(t *testing.T) {
			_, err := ddb.NewUpdate(
				s,
				ddb.LegacyUpdate{},
				nv,
				test.AlbumsPk.PkName,
				test.AlbumsPk.SkName,
			)
			t.Log(err)
			if err != nil {
				t.Error(s, err)
			}
		})
	}
}

func Test_UpdateExpr_Invalid(t *testing.T) {
	// Cannot update primary key attribs (pk or sk), so these are invalid:
	invalid := []string{
		"SET Artist = :a",
		"SET Title = :a",
		"SET #a = :a",
		"SET foo = :a, #a = :a",
		"REMOVE Artist",
		"REMOVE #a",
		"REMOVE ok REMOVE Title",
		"REMOVE ok, #a",
		"ADD Artist",
		"ADD foo, Artist",
		"REMOVE a SET a=:a", // duplicate path: a
	}
	for _, s := range invalid {
		t.Run(s, func(t *testing.T) {
			_, err := ddb.NewUpdate(
				s,
				ddb.LegacyUpdate{},
				nv,
				test.AlbumsPk.PkName,
				test.AlbumsPk.SkName,
			)
			t.Log(err)
			if err == nil {
				t.Error(s, "no error, expected one")
			}
		})
	}
}

func Test_Invalid_List_Paths(t *testing.T) {
	invalid := []string{
		"a[0, b",   // missing closing ]
		"a[], b",   // no list index
		"a[0]x[1]", // malformed (missing .)
		"a[-1]",    // negative index
		"a[x]",     // not int
		"a[xyz]",   // not int
	}
	for _, p := range invalid {
		tokens, err := expr.LexProjection(p)
		t.Log("lexer:", err)
		if err != nil {
			continue
		}
		_, _, err = ddb.ValidateExpr(tokens, nv)
		t.Log("validate:", err)
		if err == nil {
			t.Error(p, "should cause error")
		}
	}
}
