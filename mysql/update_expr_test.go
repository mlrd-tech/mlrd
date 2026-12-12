// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package mysql_test

import (
	"testing"

	"github.com/go-test/deep"
	"github.com/mlrd-tech/mlrd/ddb"
	"github.com/mlrd-tech/mlrd/ff"
	"github.com/mlrd-tech/mlrd/mysql"
	"github.com/mlrd-tech/mlrd/test"
)

type updExprTest struct {
	e  string
	nv ddb.NameValue
	// --
	sql    string // item=JSON_SET(...
	params []any  // values to sql
	pc     string // path check SQL
	pwrite string // paths written: a, #y (projection)
}

var albumsDef = &ddb.Table{
	TableName: "test",
	PrimaryKey: &ddb.Index{
		PartitionKey: "S,Artist",
		SortKey:      "S,Title",
	},
	Indexes: map[string]*ddb.Index{
		"Label": {
			PartitionKey: "S,Label",
		},
	},
}

var albumsIndexer = test.MockIndexer{
	"Artist": ddb.Value{ddb.S, "pk"},
	"Title":  ddb.Value{ddb.S, "sk"},
	"Label":  ddb.Value{ddb.S, "Label"},
	"Year":   ddb.Value{ddb.N, "Year"},
}

var genericDef = &ddb.Table{
	TableName: "generic",
	PrimaryKey: &ddb.Index{
		PartitionKey: "S,Id",
	},
}

func init() {
	if err := albumsDef.Finalize(ff.Set{}); err != nil {
		panic(err.Error())
	}
	if err := genericDef.Finalize(ff.Set{}); err != nil {
		panic(err.Error())
	}
}

func testUpdateExpr(t *testing.T, tc updExprTest) {
	t.Helper()
	e, err := ddb.NewUpdate(tc.e, ddb.LegacyUpdate{}, tc.nv, test.AlbumsPk.PkName, test.AlbumsPk.SkName)
	if err != nil {
		t.Fatal(err)
	}

	u, err := mysql.SQLUpdate(e, tc.nv, albumsIndexer, true, numberFormat)
	if err != nil {
		t.Errorf("unexpected error: %v", err)
	}

	gotSQL := u.SetSQL
	gotParams := u.Params
	gotPC := u.PathCheckSQL

	if gotSQL != tc.sql {
		t.Errorf("got:\n%s\nexpected:\n%s", gotSQL, tc.sql)
	}
	if diff := deep.Equal(gotParams, tc.params); diff != nil {
		t.Logf("params: %+v", gotParams)
		t.Errorf("params: %v", diff)
	}
	if gotPC != tc.pc {
		t.Errorf("path check: got '%s', expected: '%s'", gotPC, tc.pc)
	}
	if u.PathsWritten != tc.pwrite {
		t.Errorf("paths written: got %s, expected '%s'", u.PathsWritten, tc.pwrite)
	}
}

func Test_UpdateExpr_OneOperand(t *testing.T) {
	testcases := []updExprTest{
		{
			"REMOVE a",
			nv,
			`item=JSON_REMOVE(item, '$."a"')`,
			nil,
			"",
			"a",
		},

		{
			"REMOVE #a",
			test.MockAliases{
				Attribs: map[string]string{
					"#a": "aReal",
				},
			},
			`item=JSON_REMOVE(item, '$."aReal"')`,
			nil,
			"",
			"#a",
		},

		{
			"REMOVE a, b",
			nv,
			`item=JSON_REMOVE(item, '$."a"', '$."b"')`,
			nil,
			"",
			"a, b",
		},

		{
			"SET foo = :bar",
			test.MockAliases{
				Values: ddb.Item{
					":bar": {ddb.S, "barValue"},
				},
			},
			`item=JSON_SET(item, '$."foo"', CAST(? AS JSON))`,
			[]any{
				`{"S":"barValue"}`,
			},
			"",
			"foo",
		},

		{
			"SET foo = bar", // bar is attribute not value
			nv,
			`item=JSON_SET(item, '$."foo"', item->'$."bar"')`,
			nil,
			`JSON_VALUE(item, '$."bar"' RETURNING JSON ERROR ON EMPTY) IS NOT NULL`,
			"foo",
		},

		{
			"SET a.b = c.d",
			nv,
			`item=JSON_SET(item, '$."a".M."b"', item->'$."c".M."d"')`,
			nil,
			`JSON_VALUE(item, '$."a".M' RETURNING JSON ERROR ON EMPTY) IS NOT NULL AND JSON_VALUE(item, '$."c".M."d"' RETURNING JSON ERROR ON EMPTY) IS NOT NULL`,
			"a.b",
		},

		{
			"SET a = :a, b = :b",
			test.MockAliases{
				Values: ddb.Item{
					":a": {ddb.S, "aval"},
					":b": {ddb.S, "bval"},
				},
			},
			`item=JSON_SET(item, '$."a"', CAST(? AS JSON), '$."b"', CAST(? AS JSON))`,
			[]any{
				`{"S":"aval"}`,
				`{"S":"bval"}`,
			},
			"",
			"a, b",
		},

		{
			"SET A = if_not_exists (A, :p)",
			test.MockAliases{
				Values: ddb.Item{
					":p": {ddb.N, "15"},
				},
			},
			`item=JSON_SET(item, '$."A"', IF(JSON_CONTAINS_PATH(item, 'one', '$."A"'), item->'$."A"', CAST(? AS JSON)))`,
			[]any{
				`{"N":"15"}`,
			},
			"",
			"A",
		},

		{
			"set #r = :r",
			test.MockAliases{
				Attribs: map[string]string{
					"#r": "Rank",
				},
				Values: ddb.Item{
					":r": {ddb.N, "1"},
				},
			},
			`item=JSON_SET(item, '$."Rank"', CAST(? AS JSON))`,
			[]any{
				`{"N":"1"}`,
			},
			"",
			"#r",
		},

		{
			"SET ls = list_append(ls, :v)",
			test.MockAliases{
				Values: ddb.Item{
					":v": {ddb.L, []ddb.Value{
						{ddb.N, "1"},
					}},
				},
			},
			`item=JSON_SET(item, '$."ls"', JSON_OBJECT('L', JSON_MERGE_PRESERVE(item->'$."ls".L', CAST(? AS JSON))))`,
			[]any{
				`[{"N":"1"}]`,
			},
			`JSON_VALUE(item, '$."ls".L' RETURNING JSON ERROR ON EMPTY) IS NOT NULL`,
			"ls",
		},

		{
			"SET ls = list_append(:v, ls)",
			test.MockAliases{
				Values: ddb.Item{
					":v": {ddb.L, []ddb.Value{
						{ddb.N, "1"},
					}},
				},
			},
			`item=JSON_SET(item, '$."ls"', JSON_OBJECT('L', JSON_MERGE_PRESERVE(CAST(? AS JSON), item->'$."ls".L')))`,
			[]any{
				`[{"N":"1"}]`,
			},
			`JSON_VALUE(item, '$."ls".L' RETURNING JSON ERROR ON EMPTY) IS NOT NULL`,
			"ls",
		},

		{
			"SET ls = list_append(b.c, d[0])",
			test.MockAliases{
				Values: ddb.Item{
					":v": {ddb.L, []ddb.Value{
						{ddb.N, "1"},
					}},
				},
			},
			`item=JSON_SET(item, '$."ls"', JSON_OBJECT('L', JSON_MERGE_PRESERVE(item->'$."b".M."c".L', item->'$."d".L[0].L')))`,
			nil,
			`JSON_VALUE(item, '$."b".M."c".L' RETURNING JSON ERROR ON EMPTY) IS NOT NULL AND JSON_VALUE(item, '$."d".L[0].L' RETURNING JSON ERROR ON EMPTY) IS NOT NULL`,
			"ls",
		},

		{
			"SET L2 = list_append(if_not_exists(L2, :empty_list), :v)",
			test.MockAliases{
				Values: ddb.Item{
					":v": {ddb.L, []ddb.Value{
						{ddb.N, "1"},
					}},
					":empty_list": {ddb.L, []ddb.Value{}},
				},
			},
			`item=JSON_SET(item, '$."L2"', JSON_OBJECT('L', JSON_MERGE_PRESERVE(IF(JSON_CONTAINS_PATH(item, 'one', '$."L2"'), item->'$."L2".L', CAST(? AS JSON)), CAST(? AS JSON))))`,
			[]any{
				`[]`,
				`[{"N":"1"}]`,
			},
			"",
			"L2",
		},
	}
	for _, tc := range testcases {
		t.Run(tc.e, func(t *testing.T) {
			testUpdateExpr(t, tc)
		})
	}
}

func Test_UpdateExpr_TwoOperands(t *testing.T) {
	testcases := []updExprTest{
		{
			"SET p = p + :n",
			test.MockAliases{
				Values: ddb.Item{
					":n": {ddb.N, "2"},
				},
			},
			`item=JSON_SET(item, '$."p"', JSON_OBJECT('N', CAST(JSON_VALUE(item, '$."p".N' RETURNING ` + numberFormat + ` ERROR ON ERROR) + CAST(? AS ` + numberFormat + `) AS CHAR)))`,
			[]any{dec("2")},
			`JSON_VALUE(item, '$."p".N' RETURNING JSON ERROR ON EMPTY) IS NOT NULL`,
			"p",
		},

		{
			"SET p = q + :v",
			test.MockAliases{
				Values: ddb.Item{
					":v": {ddb.N, "15"},
				},
			},
			`item=JSON_SET(item, '$."p"', JSON_OBJECT('N', CAST(JSON_VALUE(item, '$."q".N' RETURNING ` + numberFormat + ` ERROR ON ERROR) + CAST(? AS ` + numberFormat + `) AS CHAR)))`,
			[]any{
				dec("15"),
			},
			`JSON_VALUE(item, '$."q".N' RETURNING JSON ERROR ON EMPTY) IS NOT NULL`,
			"p",
		},

		{
			"SET a.b = c.d + :v",
			test.MockAliases{
				Values: ddb.Item{
					":v": {ddb.N, "15"},
				},
			},
			`item=JSON_SET(item, '$."a".M."b"', JSON_OBJECT('N', CAST(JSON_VALUE(item, '$."c".M."d".N' RETURNING ` + numberFormat + ` ERROR ON ERROR) + CAST(? AS ` + numberFormat + `) AS CHAR)))`,
			[]any{
				dec("15"),
			},
			`JSON_VALUE(item, '$."a".M' RETURNING JSON ERROR ON EMPTY) IS NOT NULL AND JSON_VALUE(item, '$."c".M."d".N' RETURNING JSON ERROR ON EMPTY) IS NOT NULL`,
			"a.b",
		},

		{
			"SET p = :v + q",
			test.MockAliases{
				Values: ddb.Item{
					":v": {ddb.N, "17"},
				},
			},
			`item=JSON_SET(item, '$."p"', JSON_OBJECT('N', CAST(CAST(? AS ` + numberFormat + `) + JSON_VALUE(item, '$."q".N' RETURNING ` + numberFormat + ` ERROR ON ERROR) AS CHAR)))`,
			[]any{
				dec("17"),
			},
			`JSON_VALUE(item, '$."q".N' RETURNING JSON ERROR ON EMPTY) IS NOT NULL`,
			"p",
		},

		{
			"SET p = if_not_exists(q, :v1) + :v2",
			test.MockAliases{
				Values: ddb.Item{
					":v1": {ddb.N, "1"},
					":v2": {ddb.N, "2"},
				},
			},
			`item=JSON_SET(item, '$."p"', JSON_OBJECT('N', CAST(IF(JSON_CONTAINS_PATH(item, 'one', '$."q"'), JSON_VALUE(item, '$."q".N' RETURNING ` + numberFormat + ` ERROR ON EMPTY ERROR ON ERROR), CAST(? AS ` + numberFormat + `)) + CAST(? AS ` + numberFormat + `) AS CHAR)))`,
			[]any{
				dec("1"), dec("2"),
			},
			"",
			"p",
		},
	}

	for _, tc := range testcases {
		t.Run(tc.e, func(t *testing.T) {
			testUpdateExpr(t, tc)
		})
	}
}

func Test_UpdateExpr_ADD(t *testing.T) {
	testcases := []updExprTest{
		{
			"ADD n :n",
			test.MockAliases{
				Values: ddb.Item{
					":n": {ddb.N, "2"},
				},
			},
			`item=JSON_SET(item, '$."n"', JSON_OBJECT('N', CAST(JSON_VALUE(item, '$."n".N' RETURNING ` + numberFormat + ` DEFAULT '0' ON EMPTY ERROR ON ERROR) + CAST(? AS ` + numberFormat + `) AS CHAR)))`,
			[]any{dec("2")},
			`(NOT JSON_CONTAINS_PATH(item, 'one', '$."n"') OR JSON_VALUE(item, '$."n".N' RETURNING JSON ERROR ON EMPTY) IS NOT NULL)`,
			"n",
		},
		{
			"ADD ss :s",
			test.MockAliases{
				Values: ddb.Item{
					":s": {ddb.SS, ddb.NewSet("a")},
				},
			},
			`item=JSON_SET(item, '$."ss"', JSON_OBJECT('SS', JSON_MERGE_PATCH(IFNULL(item->'$."ss".SS', JSON_OBJECT()), ?)))`,
			[]any{`{"a":0}`},
			`(NOT JSON_CONTAINS_PATH(item, 'one', '$."ss"') OR JSON_VALUE(item, '$."ss".SS' RETURNING JSON ERROR ON EMPTY) IS NOT NULL)`,
			"ss",
		},
		{
			"ADD a :a, b :b",
			test.MockAliases{
				Values: ddb.Item{
					":a": {ddb.N, "8"},
					":b": {ddb.NS, ddb.NewSet("9")},
				},
			},
			`item=JSON_SET(item, '$."a"', JSON_OBJECT('N', CAST(JSON_VALUE(item, '$."a".N' RETURNING ` + numberFormat + ` DEFAULT '0' ON EMPTY ERROR ON ERROR) + CAST(? AS ` + numberFormat + `) AS CHAR)), '$."b"', JSON_OBJECT('NS', JSON_MERGE_PATCH(IFNULL(item->'$."b".NS', JSON_OBJECT()), ?)))`,
			[]any{dec("8"), `{"9":0}`},
			`(NOT JSON_CONTAINS_PATH(item, 'one', '$."a"') OR JSON_VALUE(item, '$."a".N' RETURNING JSON ERROR ON EMPTY) IS NOT NULL) AND (NOT JSON_CONTAINS_PATH(item, 'one', '$."b"') OR JSON_VALUE(item, '$."b".NS' RETURNING JSON ERROR ON EMPTY) IS NOT NULL)`,
			"a, b",
		},
	}
	for _, tc := range testcases {
		t.Run(tc.e, func(t *testing.T) {
			testUpdateExpr(t, tc)
		})
	}
}

func Test_UpdateExpr_DELETE(t *testing.T) {
	testcases := []updExprTest{
		{
			"DELETE n :n",
			test.MockAliases{
				Values: ddb.Item{
					":n": {ddb.NS, ddb.NewSet("2")},
				},
			},
			`item=JSON_REMOVE(item, '$."n".NS."2"'), item=IF(JSON_LENGTH(item, '$."n".NS')=0, JSON_REMOVE(item, '$."n"'), item)`,
			[]any{},
			"",
			"n",
		},
		{
			"DELETE s1 :s1, n2 :n2",
			test.MockAliases{
				Values: ddb.Item{
					":s1": {ddb.SS, ddb.NewSet("foo")},
					":n2": {ddb.NS, ddb.NewSet("0")},
				},
			},
			`item=JSON_REMOVE(item, '$."s1".SS."foo"', '$."n2".NS."0"'), item=IF(JSON_LENGTH(item, '$."n2".NS')=0, JSON_REMOVE(item, '$."n2"'), item), item=IF(JSON_LENGTH(item, '$."s1".SS')=0, JSON_REMOVE(item, '$."s1"'), item)`,
			[]any{},
			"",
			"n2, s1",
		},
	}
	for _, tc := range testcases {
		t.Run(tc.e, func(t *testing.T) {
			testUpdateExpr(t, tc)
		})
	}
}

func Test_UpdateExpr_Invalid(t *testing.T) {
	nv := test.MockAliases{
		Attribs: map[string]string{
			"#y": "Year",
		},
		Values: ddb.Item{
			":s": ddb.Value{ddb.S, "foo"},
			":n": ddb.Value{ddb.N, "1"},
		},
	}

	invalid := []string{
		"set Label = :n",       // Label is S but value is N -> error
		"set Tracks = :s + :n", // cannot +/- non-numeric
	}
	for _, s := range invalid {
		e, err := ddb.NewUpdate(s, ddb.LegacyUpdate{}, nv, "Artist", "Title")
		test.Nil(t, err)
		_, err = mysql.SQLUpdate(e, nv, albumsIndexer, true, "DECIMAL(10,2)")
		t.Log(s, err)
		if err == nil {
			t.Errorf(s, "should error")
		}
	}
}

func Test_UpdateExpr_Multi_Action(t *testing.T) {
	testcases := []updExprTest{
		{
			"REMOVE a SET b = a, c = b",
			test.MockAliases{
				Values: ddb.Item{
					":n": {ddb.N, "2"},
				},
			},
			`item=JSON_REMOVE(JSON_SET(item, '$."b"', item->'$."a"', '$."c"', item->'$."b"'), '$."a"')`,
			nil,
			`JSON_VALUE(item, '$."a"' RETURNING JSON ERROR ON EMPTY) IS NOT NULL AND JSON_VALUE(item, '$."b"' RETURNING JSON ERROR ON EMPTY) IS NOT NULL`,
			"a, b, c",
		},

		{
			"SET a=b DELETE tags :t",
			test.MockAliases{
				Values: ddb.Item{":t": {ddb.SS, ddb.NewSet("foo")}},
			},
			`item=JSON_REMOVE(JSON_SET(item, '$."a"', item->'$."b"'), '$."tags".SS."foo"'), item=IF(JSON_LENGTH(item, '$."tags".SS')=0, JSON_REMOVE(item, '$."tags"'), item)`,
			nil,
			`JSON_VALUE(item, '$."b"' RETURNING JSON ERROR ON EMPTY) IS NOT NULL`,
			"a, tags",
		},
	}
	for _, tc := range testcases {
		t.Run(tc.e, func(t *testing.T) {
			testUpdateExpr(t, tc)
		})
	}
}

func Test_UpdateExpr_Nested_Func(t *testing.T) {
	one, _ := ddb.NewNumber("1")
	two, _ := ddb.NewNumber("2")
	nv := test.MockAliases{
		Values: ddb.Item{
			":v": {ddb.N, "1"},
			":n": {ddb.N, "2"},
			":l": {ddb.L, []ddb.Value{{ddb.S, "a"}}},
		},
	}
	testcases := []updExprTest{
		{
			"SET z = if_not_exists(z, if_not_exists(y, :v))",
			nv,
			`item=JSON_SET(item, '$."z"', IF(JSON_CONTAINS_PATH(item, 'one', '$."z"'), item->'$."z"', IF(JSON_CONTAINS_PATH(item, 'one', '$."y"'), item->'$."y"', CAST(? AS JSON))))`,
			[]any{`{"N":"1"}`},
			``,
			`z`,
		},

		{
			"SET q = if_not_exists(q, if_not_exists(y, a))",
			nv,
			`item=JSON_SET(item, '$."q"', IF(JSON_CONTAINS_PATH(item, 'one', '$."q"'), item->'$."q"', IF(JSON_CONTAINS_PATH(item, 'one', '$."y"'), item->'$."y"', item->'$."a"')))`,
			nil,
			`JSON_VALUE(item, '$."a"' RETURNING JSON ERROR ON EMPTY) IS NOT NULL`,
			`q`,
		},

		{
			"SET r = if_not_exists(z, if_not_exists(y, if_not_exists(x, :v)))",
			nv,
			`item=JSON_SET(item, '$."r"', IF(JSON_CONTAINS_PATH(item, 'one', '$."z"'), item->'$."z"', IF(JSON_CONTAINS_PATH(item, 'one', '$."y"'), item->'$."y"', IF(JSON_CONTAINS_PATH(item, 'one', '$."x"'), item->'$."x"', CAST(? AS JSON)))))`,
			[]any{`{"N":"1"}`},
			``,
			`r`,
		},

		{
			"SET p = if_not_exists(p, if_not_exists(d, :n)) + :v",
			nv,
			`item=JSON_SET(item, '$."p"', JSON_OBJECT('N', CAST(IF(JSON_CONTAINS_PATH(item, 'one', '$."p"'), JSON_VALUE(item, '$."p".N' RETURNING ` + numberFormat + ` ERROR ON EMPTY ERROR ON ERROR), IF(JSON_CONTAINS_PATH(item, 'one', '$."d"'), JSON_VALUE(item, '$."d".N' RETURNING ` + numberFormat + ` ERROR ON EMPTY ERROR ON ERROR), CAST(? AS DECIMAL(65,30)))) + CAST(? AS DECIMAL(65,30)) AS CHAR)))`,
			[]any{two, one},
			``,
			`p`,
		},

		{
			"SET l = list_append(if_not_exists(l, if_not_exists(l3, :l)), :l)",
			nv,
			`item=JSON_SET(item, '$."l"', JSON_OBJECT('L', JSON_MERGE_PRESERVE(IF(JSON_CONTAINS_PATH(item, 'one', '$."l"'), item->'$."l".L', IF(JSON_CONTAINS_PATH(item, 'one', '$."l3"'), item->'$."l3".L', CAST(? AS JSON))), CAST(? AS JSON))))`,
			[]any{`[{"S":"a"}]`, `[{"S":"a"}]`},
			``,
			`l`,
		},
	}
	for _, tc := range testcases {
		t.Run(tc.e, func(t *testing.T) {
			testUpdateExpr(t, tc)
		})
	}
}
