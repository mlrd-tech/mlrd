// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package mysql_test

import (
	"testing"

	"github.com/go-test/deep"
	"github.com/shopspring/decimal"

	"github.com/mlrd-tech/mlrd/db"
	"github.com/mlrd-tech/mlrd/ddb"
	"github.com/mlrd-tech/mlrd/mysql"
	"github.com/mlrd-tech/mlrd/test"
	ds "github.com/mlrd-tech/mlrd/test/dataset"
)

func dec(s string) decimal.Decimal {
	dec, err := ddb.NewNumber(s)
	if err != nil {
		panic(err.Error())
	}
	return dec
}

var nv = test.NoAliases // no names, no values

type exprTest struct {
	e      string
	nv     ddb.NameValue
	sql    string
	params []any
}

var numberFormat = mysql.DefaultNumberFormat

func runExpr(t *testing.T, tests []exprTest) {
	t.Helper()
	for _, tc := range tests {
		e, err := ddb.NewCondition(tc.e, nil, tc.nv, test.AlbumsPk.PkName, test.AlbumsPk.SkName)
		if err != nil {
			t.Fatal(tc.e, err)
		}

		gotSQL, gotParams, err := mysql.SQLCondition(
			e.Expr,
			tc.nv,
			albumsIndexer,
			numberFormat,
		)
		if err != nil {
			t.Error(tc.e, err)
		}
		if gotSQL != tc.sql {
			t.Errorf("%s\n     got: '%s'\nexpected: '%s'", tc.e, gotSQL, tc.sql)
		}
		if tc.params != nil {
			if diff := deep.Equal(gotParams, tc.params); diff != nil {
				t.Error(tc.e, "params", diff)
			}
		}
	}
}

func Test_ConditionExpr_Cmp(t *testing.T) {
	xyzVals := test.MockAliases{
		Values: ddb.Item{
			":x": {ddb.S, "x-val"},
			":v": {ddb.S, "v-val"},
		},
	}

	runExpr(t, []exprTest{
		{
			"a < b", nv,
			`(CASE JSON_VALUE(JSON_KEYS(item, '$."a"'),'$[0]') WHEN 'N' THEN JSON_VALUE(item, '$."a".N' RETURNING ` + numberFormat + `) < JSON_VALUE(item, '$."b".N' RETURNING ` + numberFormat + `) WHEN 'S' THEN JSON_VALUE(item, '$."a".S' RETURNING CHAR) < JSON_VALUE(item, '$."b".S' RETURNING CHAR) WHEN 'B' THEN FROM_BASE64(JSON_VALUE(item, '$."a".B' RETURNING CHAR)) < FROM_BASE64(JSON_VALUE(item, '$."b".B' RETURNING CHAR)) ELSE FALSE END)`,
			nil,
		},
		{
			"a <= b", nv,
			`(CASE JSON_VALUE(JSON_KEYS(item, '$."a"'),'$[0]') WHEN 'N' THEN JSON_VALUE(item, '$."a".N' RETURNING ` + numberFormat + `) <= JSON_VALUE(item, '$."b".N' RETURNING ` + numberFormat + `) WHEN 'S' THEN JSON_VALUE(item, '$."a".S' RETURNING CHAR) <= JSON_VALUE(item, '$."b".S' RETURNING CHAR) WHEN 'B' THEN FROM_BASE64(JSON_VALUE(item, '$."a".B' RETURNING CHAR)) <= FROM_BASE64(JSON_VALUE(item, '$."b".B' RETURNING CHAR)) ELSE FALSE END)`,
			nil,
		},
		{
			"a > b", nv,
			`(CASE JSON_VALUE(JSON_KEYS(item, '$."a"'),'$[0]') WHEN 'N' THEN JSON_VALUE(item, '$."a".N' RETURNING ` + numberFormat + `) > JSON_VALUE(item, '$."b".N' RETURNING ` + numberFormat + `) WHEN 'S' THEN JSON_VALUE(item, '$."a".S' RETURNING CHAR) > JSON_VALUE(item, '$."b".S' RETURNING CHAR) WHEN 'B' THEN FROM_BASE64(JSON_VALUE(item, '$."a".B' RETURNING CHAR)) > FROM_BASE64(JSON_VALUE(item, '$."b".B' RETURNING CHAR)) ELSE FALSE END)`,
			nil,
		},
		{
			"a >= b", nv,
			`(CASE JSON_VALUE(JSON_KEYS(item, '$."a"'),'$[0]') WHEN 'N' THEN JSON_VALUE(item, '$."a".N' RETURNING ` + numberFormat + `) >= JSON_VALUE(item, '$."b".N' RETURNING ` + numberFormat + `) WHEN 'S' THEN JSON_VALUE(item, '$."a".S' RETURNING CHAR) >= JSON_VALUE(item, '$."b".S' RETURNING CHAR) WHEN 'B' THEN FROM_BASE64(JSON_VALUE(item, '$."a".B' RETURNING CHAR)) >= FROM_BASE64(JSON_VALUE(item, '$."b".B' RETURNING CHAR)) ELSE FALSE END)`,
			nil,
		},

		{"a <> b", nv, `IFNULL(item->'$."a"' <> item->'$."b"', TRUE)`, nil},
		{"a<>b", nv, `IFNULL(item->'$."a"' <> item->'$."b"', TRUE)`, nil},
		{"a = b", nv, `item->'$."a"' = item->'$."b"'`, nil},
		{"a=b", nv, `item->'$."a"' = item->'$."b"'`, nil},

		// These attributes are pk and sk (see expr_test.go), so they are
		// rewritten to match the corresponding table columns
		{
			"Artist=:v1 AND Title > :v2",
			test.MockAliases{
				Values: ddb.Item{
					":v1": {ddb.S, "val1"},
					":v2": {ddb.S, "val2"},
				},
			},
			`pk = ? AND sk > ?`,
			[]any{string("val1"), string("val2")},
		},

		{
			"AA=:v1 AND BB > :v2",
			test.MockAliases{
				Values: ddb.Item{
					":v1": {ddb.S, "val1"},
					":v2": {ddb.S, "val2"},
				},
			},
			`JSON_VALUE(item, '$."AA".S' RETURNING CHAR) = ? AND JSON_VALUE(item, '$."BB".S' RETURNING CHAR) > ?`,
			[]any{string("val1"), string("val2")},
		},

		// Sets and maps can be compared
		{
			"tracks = :t",
			test.MockAliases{
				Values: ddb.Item{
					":t": {ddb.SS, ddb.NewSet(
						"Kiss on My List",
						"You Make My Dreams",
					)},
				},
			},
			`item->'$."tracks"' = CAST(? AS JSON)`,
			[]any{string(`{"SS":{"Kiss on My List":0,"You Make My Dreams":0}}`)},
		},

		{
			`#YY > :y`,
			test.MockAliases{
				Attribs: test.Alias("#YY", "Year"),
				Values:  ddb.Item{":y": {ddb.N, "1980"}},
			},
			`Year > CAST(? AS ` + numberFormat + `)`,
			[]any{dec("1980")},
		},

		{
			`NOT (a = :v OR b = :v)`, xyzVals,
			`NOT IFNULL((JSON_VALUE(item, '$."a".S' RETURNING CHAR) = ? OR JSON_VALUE(item, '$."b".S' RETURNING CHAR) = ?), FALSE)`,
			nil,
		},
		{
			`NOT (a = :v) AND b = :v`, xyzVals,
			`NOT IFNULL((JSON_VALUE(item, '$."a".S' RETURNING CHAR) = ?), FALSE) AND JSON_VALUE(item, '$."b".S' RETURNING CHAR) = ?`,
			nil,
		},
		{
			`(NOT a = :v) AND b = :v`, xyzVals,
			`(NOT IFNULL(JSON_VALUE(item, '$."a".S' RETURNING CHAR) = ?, FALSE)) AND JSON_VALUE(item, '$."b".S' RETURNING CHAR) = ?`,
			nil,
		},
		{
			`NOT a = :v AND b = :v`, xyzVals,
			`NOT IFNULL(JSON_VALUE(item, '$."a".S' RETURNING CHAR) = ?, FALSE) AND JSON_VALUE(item, '$."b".S' RETURNING CHAR) = ?`,
			nil,
		},
	})
}

func Test_ConditionExpr_LogicalOps(t *testing.T) {
	xyz := test.MockAliases{
		Values: ddb.Item{
			":x": ddb.Value{ddb.S, "x"},
			":y": ddb.Value{ddb.S, "y"},
			":z": ddb.Value{ddb.S, "z"},
		},
	}

	runExpr(t, []exprTest{
		{
			"a < b and foo <> bar", nv,
			`(CASE JSON_VALUE(JSON_KEYS(item, '$."a"'),'$[0]') WHEN 'N' THEN JSON_VALUE(item, '$."a".N' RETURNING ` + numberFormat + `) < JSON_VALUE(item, '$."b".N' RETURNING ` + numberFormat + `) WHEN 'S' THEN JSON_VALUE(item, '$."a".S' RETURNING CHAR) < JSON_VALUE(item, '$."b".S' RETURNING CHAR) WHEN 'B' THEN FROM_BASE64(JSON_VALUE(item, '$."a".B' RETURNING CHAR)) < FROM_BASE64(JSON_VALUE(item, '$."b".B' RETURNING CHAR)) ELSE FALSE END) and IFNULL(item->'$."foo"' <> item->'$."bar"', TRUE)`, nil,
		},
		{
			"a = b or foo = bar", nv,
			`item->'$."a"' = item->'$."b"' or item->'$."foo"' = item->'$."bar"'`, nil,
		},
		{
			"(a=:x or b=:y) and c=:z", xyz,
			`(JSON_VALUE(item, '$."a".S' RETURNING CHAR) = ? or JSON_VALUE(item, '$."b".S' RETURNING CHAR) = ?) and JSON_VALUE(item, '$."c".S' RETURNING CHAR) = ?`,
			[]any{`x`, `y`, `z`},
		},
		{
			"((a=:x or b=:y) and c=:z)", xyz,
			`((JSON_VALUE(item, '$."a".S' RETURNING CHAR) = ? or JSON_VALUE(item, '$."b".S' RETURNING CHAR) = ?) and JSON_VALUE(item, '$."c".S' RETURNING CHAR) = ?)`,
			[]any{`x`, `y`, `z`},
		},
		{
			"not a=:x and not b=:x", xyz,
			`not IFNULL(JSON_VALUE(item, '$."a".S' RETURNING CHAR) = ?, FALSE) and not IFNULL(JSON_VALUE(item, '$."b".S' RETURNING CHAR) = ?, FALSE)`,
			[]any{`x`, `x`},
		},
		{
			"not a = :z", xyz,
			`not IFNULL(JSON_VALUE(item, '$."a".S' RETURNING CHAR) = ?, FALSE)`,
			[]any{`z`},
		},
		{
			"x=:x or not z=:z", xyz,
			`JSON_VALUE(item, '$."x".S' RETURNING CHAR) = ? or not IFNULL(JSON_VALUE(item, '$."z".S' RETURNING CHAR) = ?, FALSE)`,
			[]any{`x`, `z`},
		},
	})
}

func Test_ConditionExpr_Funcs(t *testing.T) {
	runExpr(t, []exprTest{
		{
			"attribute_exists(Foo)",
			nv,
			`JSON_CONTAINS_PATH(item, 'one', '$."Foo"')`,
			nil,
		},
		{
			"attribute_exists(#a.#b)",
			test.MockAliases{
				Attribs: map[string]string{
					"#a": "Aname",
					"#b": "Bname",
				},
			},
			`JSON_CONTAINS_PATH(item, 'one', '$."Aname".M."Bname"')`,
			nil,
		},

		{
			"attribute_not_exists(Foo)",
			nv,
			`NOT JSON_CONTAINS_PATH(item, 'one', '$."Foo"')`,
			nil,
		},

		{
			"begins_with(#s, :p)",
			test.MockAliases{
				Attribs: map[string]string{
					"#s": "something",
				},
				Values: ddb.Item{
					":p": {ddb.S, "pval"},
				},
			},
			`JSON_VALUE(item, '$."something".S' RETURNING CHAR) LIKE ?`,
			[]any{"pval%"},
		},

		{
			"begins_with(#s, :p)",
			test.MockAliases{
				Attribs: map[string]string{"#s": "something"},
				Values:  ddb.Item{":p": {ddb.S, "100%"}},
			},
			`JSON_VALUE(item, '$."something".S' RETURNING CHAR) LIKE ?`,
			[]any{`100\%%`},
		},

		{
			"begins_with(chk, :e)",
			test.MockAliases{
				Values: ddb.Item{":e": {ddb.B, []byte{0xee, 0xee, 0xee}}},
			},
			`LEFT(FROM_BASE64(JSON_VALUE(item, '$."chk".B' RETURNING CHAR)), 3) = ?`,
			[]any{[]byte{0xee, 0xee, 0xee}},
		},

		{
			"contains(Colors, :c)",
			test.MockAliases{
				Values: ddb.Item{
					":c": {ddb.S, "green"},
				},
			},
			`(CASE JSON_VALUE(JSON_KEYS(item, '$."Colors"'),'$[0]') WHEN 'S' THEN JSON_VALUE(item, '$."Colors".S' RETURNING CHAR) LIKE ? WHEN 'L' THEN JSON_OVERLAPS(item->'$."Colors".L', JSON_ARRAY(CAST(? AS JSON))) WHEN 'SS' THEN JSON_CONTAINS(item, ?, '$."Colors".SS') ELSE FALSE END)`,
			[]any{`%green%`, `{"S":"green"}`, `{"green":0}`},
		},

		{
			"attribute_type(Colors, :t)",
			test.MockAliases{
				Values: ddb.Item{
					":t": {ddb.S, "N"},
				},
			},
			`JSON_CONTAINS_PATH(item, 'one', '$."Colors".N')`,
			[]any{},
		},

		{
			"size(#n) <= :n",
			test.MockAliases{
				Attribs: test.Alias("#n", "Name"),
				Values:  ddb.Item{":n": {ddb.N, "255"}},
			},
			`(CASE JSON_VALUE(JSON_KEYS(item, '$."Name"'),'$[0]') WHEN 'S' THEN CHAR_LENGTH(JSON_VALUE(item, '$."Name".S' RETURNING CHAR)) WHEN 'B' THEN LENGTH(FROM_BASE64(JSON_VALUE(item, '$."Name".B' RETURNING CHAR))) ELSE JSON_LENGTH(item->'$."Name".*', '$[0]') END) <= CAST(? AS ` + numberFormat + `)`,
			[]any{dec("255")},
		},
	})
}

func Test_ConditionExpr_Between(t *testing.T) {
	nv := test.MockAliases{
		Values: ddb.Item{
			":low":  {ddb.N, "10"},
			":high": {ddb.N, "20"},
			":a":    {ddb.S, "a"},
			":z":    {ddb.S, "z"},
		},
	}

	runExpr(t, []exprTest{
		{
			"Price BETWEEN :low AND :high", nv,
			`JSON_VALUE(item, '$."Price".N' RETURNING ` + numberFormat + `) BETWEEN CAST(? AS ` + numberFormat + `) AND CAST(? AS ` + numberFormat + `)`,
			[]any{dec("10"), dec("20")},
		},
		{
			"c BETWEEN :a AND :z", nv,
			`JSON_VALUE(item, '$."c".S' RETURNING CHAR) BETWEEN ? AND ?`,
			[]any{"a", "z"},
		},
		{
			"c BETWEEN size(a) AND :z", nv,
			`FALSE /* BETWEEN type mismatch */`,
			nil,
		},
		{
			"size(a) BETWEEN :low AND :high", nv,
			`(CASE JSON_VALUE(JSON_KEYS(item, '$."a"'),'$[0]') WHEN 'S' THEN CHAR_LENGTH(JSON_VALUE(item, '$."a".S' RETURNING CHAR)) WHEN 'B' THEN LENGTH(FROM_BASE64(JSON_VALUE(item, '$."a".B' RETURNING CHAR))) ELSE JSON_LENGTH(item->'$."a".*', '$[0]') END) BETWEEN CAST(? AS ` + numberFormat + `) AND CAST(? AS ` + numberFormat + `)`,
			[]any{dec("10"), dec("20")},
		},
	})
}

func Test_ConditionExpr_IN(t *testing.T) {
	runExpr(t, []exprTest{
		{
			"Foo IN (:v1, :v2)",
			test.MockAliases{
				Values: ddb.Item{
					":v1": {ddb.N, "1"},
					":v2": {ddb.N, "2"},
				},
			},
			`JSON_VALUE(item, '$."Foo".N' RETURNING ` + numberFormat + `) IN (CAST(? AS ` + numberFormat + `), CAST(? AS ` + numberFormat + `))`,
			[]any{dec("1"), dec("2")},
		},
	})
}

func Test_ConditionExpr_WithData(t *testing.T) {
	h := &test.Harness{
		Test:      t,
		StoreTest: true,
		DataStore: db.MYSQL,
	}
	h.Init(ds.Albums1, ds.Complex1)  // create tables on startup
	h.Load(ds.Albums1, false, true)  // load data
	h.Load(ds.Complex1, false, true) // load data

	t.Run("simple", func(t *testing.T) {
		albums := ds.Albums1.TableName
		s := h.Store(albums)

		q := &ddb.Select{
			TableName:              albums,
			KeyConditionExpression: "Artist=:a",
			FilterExpression:       "Title = :t",
			ExpressionAttributeValues: ddb.Item{
				":a": {ddb.S, "Radio Head"},
				":t": {ddb.S, "OK Computer"}, // MATCHES
			},
		}
		q.ParseExpressions(test.AlbumsPk) // API calls this before store
		got, err := s.Select(test.Ctx, q)
		h.MatchesN(1, got.Items, err)

		q = &ddb.Select{
			TableName:                albums,
			KeyConditionExpression:   "Artist=:a",
			FilterExpression:         "#y = :y",
			ExpressionAttributeNames: map[string]string{"#y": "Year"},
			ExpressionAttributeValues: ddb.Item{
				":a": {ddb.S, "Radio Head"},
				":y": {ddb.N, "1999"}, // MATCHES
			},
		}
		q.ParseExpressions(test.AlbumsPk) // API calls this before store
		got, err = s.Select(test.Ctx, q)
		h.MatchesN(1, got.Items, err)

		// Deep path --------------------------------------------------------

		generic := ds.Complex1.TableName
		s2 := h.Store(generic)
		q = &ddb.Select{
			TableName:              generic,
			KeyConditionExpression: "Id=:a",
			FilterExpression:       "aMap.val2.val3 = :v",
			ExpressionAttributeValues: ddb.Item{
				":a": {ddb.S, "every-data-type"},
				":v": {ddb.N, "3"}, // MATCHES
			},
		}
		q.ParseExpressions(test.GenericPk) // API calls this before store
		got, err = s2.Select(test.Ctx, q)
		h.MatchesN(1, got.Items, err)

		// Path as value ----------------------------------------------------

		q = &ddb.Select{
			TableName:              generic,
			KeyConditionExpression: "Id=:a",
			FilterExpression:       "foo1 = foo2",
			ExpressionAttributeValues: ddb.Item{
				":a": {ddb.S, "path-value"},
				//":v": {ddb.N, "3"}, // MATCHES
			},
		}
		q.ParseExpressions(test.GenericPk) // API calls this before store
		got, err = s2.Select(test.Ctx, q)
		h.MatchesN(1, got.Items, err)

		q.FilterExpression = "cost BETWEEN n1 AND n100"
		q.ParseExpressions(test.GenericPk) // API calls this before store
		got, err = s2.Select(test.Ctx, q)
		h.MatchesN(1, got.Items, err)

		// NOT and non-existing attribute -----------------------------------
		// Condition "NOT sales = 0" should be TRUE because attribute sales
		// doesn't exist, so in DDB parlance sales isn't zero, but in SQL the
		// result is NULL which is treated as FALSE for predicate logic. So
		// this request should return the matching row if its DDB parlance
		// is correct.
		q = &ddb.Select{
			TableName:              albums,
			KeyConditionExpression: "Artist=:a and Title=:t ",
			FilterExpression:       "NOT sales = :n",
			ExpressionAttributeValues: ddb.Item{
				":a": {ddb.S, "Radio Head"},
				":t": {ddb.S, "OK Computer"},
				":n": {ddb.N, "1"},
			},
		}
		q.ParseExpressions(test.AlbumsPk) // API calls this before store
		got, err = s.Select(test.Ctx, q)
		h.MatchesN(1, got.Items, err)
	})

	t.Run("path_as_value", func(t *testing.T) {
		generic := ds.Complex1.TableName
		s := h.Store(generic)
		row := test.GetRow(ds.Complex1, "Id", "every-data-type")

		attribs := []string{"aBinary", "aBoolTrue", "aNull", "aNumber", "aString"}
		for _, a := range attribs {
			q := &ddb.Select{
				TableName:              generic,
				KeyConditionExpression: "Id=:id",
				FilterExpression:       ":v=" + a,
				ExpressionAttributeValues: ddb.Item{
					":id": {ddb.S, "every-data-type"},
					":v":  row.Item[a],
				},
			}
			q.ParseExpressions(test.GenericPk) // API calls this before store
			got, err := s.Select(test.Ctx, q)
			h.Nil(err)
			if n := len(got.Items); n != 1 {
				t.Error(a, "got", n, "rows, expected 1")
			}
		}

		// -- Sets ----------------------------------------------------------

		type setTest struct {
			a string
			v string
			c ddb.Code
		}
		setVals := []setTest{
			{"aBinarySet", "DAAMAAwPDw8=", ddb.B},
			{"aNumberSet", "5", ddb.N},
			{"aStringSet", "string5", ddb.S},
		}
		for _, c := range setVals {
			q := &ddb.Select{
				TableName:              generic,
				KeyConditionExpression: "Id=:id",
				FilterExpression:       "contains(" + c.a + ", :v)",
				ExpressionAttributeValues: ddb.Item{
					":id": {ddb.S, "every-data-type"},
					":v":  {c.c, c.v},
				},
			}
			q.ParseExpressions(test.GenericPk) // API calls this before store
			got, err := s.Select(test.Ctx, q)
			h.Nil(err)
			if n := len(got.Items); n != 1 {
				t.Error(c.a, "got", n, "rows, expected 1")
			}
		}

		// -- List values ---------------------------------------------------

		// String
		q := &ddb.Select{
			TableName:              generic,
			KeyConditionExpression: "Id=:id",
			FilterExpression:       ":v = aList[0]",
			ExpressionAttributeValues: ddb.Item{
				":id": {ddb.S, "every-data-type"},
				":v":  {ddb.S, "string1"},
			},
		}
		q.ParseExpressions(test.GenericPk) // API calls this before store
		got, err := s.Select(test.Ctx, q)
		h.Nil(err)
		if n := len(got.Items); n != 1 {
			t.Error("aList[0].S got", n, "rows, expected 1")
		}

		// String in nested list
		q = &ddb.Select{
			TableName:              generic,
			KeyConditionExpression: "Id=:id",
			FilterExpression:       ":v = aList[2][0]", // nested list value
			ExpressionAttributeValues: ddb.Item{
				":id": {ddb.S, "every-data-type"},
				":v":  {ddb.S, "string2"},
			},
		}
		q.ParseExpressions(test.GenericPk) // API calls this before store
		got, err = s.Select(test.Ctx, q)
		h.Nil(err)
		if n := len(got.Items); n != 1 {
			t.Error("aList[2][0].S got", n, "rows, expected 1")
		}

		// Number
		q = &ddb.Select{
			TableName:              generic,
			KeyConditionExpression: "Id=:id",
			FilterExpression:       ":v = aList[1]",
			ExpressionAttributeValues: ddb.Item{
				":id": {ddb.S, "every-data-type"},
				":v":  {ddb.N, "1"},
			},
		}
		q.ParseExpressions(test.GenericPk) // API calls this before store
		got, err = s.Select(test.Ctx, q)
		h.Nil(err)
		if n := len(got.Items); n != 1 {
			t.Error("aList[1].N got", n, "rows, expected 1")
		}

		// -- Map values ----------------------------------------------------

		q = &ddb.Select{
			TableName:              generic,
			KeyConditionExpression: "Id=:id",
			FilterExpression:       ":v = aMap.val1",
			ExpressionAttributeValues: ddb.Item{
				":id": {ddb.S, "every-data-type"},
				":v":  {ddb.S, "string3"},
			},
		}
		q.ParseExpressions(test.GenericPk) // API calls this before store
		got, err = s.Select(test.Ctx, q)
		h.Nil(err)
		if n := len(got.Items); n != 1 {
			t.Error("aMap.val1.S got", n, "rows, expected 1")
		}

		// Nested map and number
		q = &ddb.Select{
			TableName:              generic,
			KeyConditionExpression: "Id=:id",
			FilterExpression:       ":v = aMap.val2.val3",
			ExpressionAttributeValues: ddb.Item{
				":id": {ddb.S, "every-data-type"},
				":v":  {ddb.N, "3"},
			},
		}
		q.ParseExpressions(test.GenericPk) // API calls this before store
		got, err = s.Select(test.Ctx, q)
		h.Nil(err)
		if n := len(got.Items); n != 1 {
			t.Error("aMap.val2.val3.N got", n, "rows, expected 1")
		}
	})

	t.Run("attribute_funcs", func(t *testing.T) {
		albums := ds.Albums1.TableName
		s := h.Store(albums)

		allAlbums := ds.Albums1.Rows
		albumKeys := make([]ddb.Item, len(allAlbums))
		albumItems := make([]ddb.Item, len(allAlbums))
		for i, r := range allAlbums {
			albumKeys[i] = ds.Albums1.Key(r)
			albumItems[i] = r.Item
		}
		pat := test.GetRow(ds.Albums1, "Artist", "Pat Benatar")
		patKey := ds.Albums1.Key(pat)

		taylor := test.GetRow(ds.Albums1, "Artist", "Taylor Dayne")
		taylorKey := ds.Albums1.Key(taylor)

		radioHead := test.GetRow(ds.Albums1, "Artist", "Radio Head")
		radioHeadKey := ds.Albums1.Key(radioHead)

		//
		// attribute_exists
		//
		pk, sk := test.AlbumsPk.PkName, test.AlbumsPk.SkName

		item := &ddb.WriteItem{
			TableName:           albums,
			ConditionExpression: "attribute_exists(foo)", // FALSE
			Key:                 radioHeadKey,
		}
		item.ParseExpressions(pk, sk) // API calls this before store
		h.CondFail(s.DeleteOne(test.Ctx, item))
		h.AssertTables(albums, nil, allAlbums)

		item = &ddb.WriteItem{
			TableName:           albums,
			ConditionExpression: "attribute_exists(Year)", // TRUE
			Key:                 radioHeadKey,
		}
		item.ParseExpressions(pk, sk) // API calls this before store
		del, err := s.DeleteOne(test.Ctx, item)
		h.Nil(err, del)
		h.AssertTables(albums, nil, []test.Row{pat, taylor})

		// Deep paths (reading, not deleting item like above) ---------------

		generic := ds.Complex1.TableName
		s2 := h.Store(generic)
		q := &ddb.Select{
			TableName:              generic,
			KeyConditionExpression: "Id=:a",
			ExpressionAttributeValues: ddb.Item{
				":a": {ddb.S, "projection1"},
			},
			FilterExpression: "attribute_exists(aMap.aMap.aString)",
		}
		q.ParseExpressions(test.GenericPk) // API calls this before store
		got, err := s2.Select(test.Ctx, q)
		h.MatchesN(1, got.Items, err)

		// Make sure it's not a fluke: remove the "g" in "aString" so the
		// attribute name no longer matches, then 0 items returned
		q.FilterExpression = "attribute_exists(aMap.aMap.aStrin)"
		q.ParseExpressions(test.GenericPk) // API calls this before store
		got, err = s2.Select(test.Ctx, q)
		h.MatchesN(0, got.Items, err)

		// Can check if a list item exist. True if in range, else false.
		// aList has 2 values, so [0] will match but [2] will not.
		q.FilterExpression = "attribute_exists(aList[0])"
		q.ParseExpressions(test.GenericPk) // API calls this before store
		got, err = s2.Select(test.Ctx, q)
		h.MatchesN(1, got.Items, err)

		q.FilterExpression = "attribute_exists(aList[2])"
		q.ParseExpressions(test.GenericPk) // API calls this before store
		got, err = s2.Select(test.Ctx, q)
		h.MatchesN(0, got.Items, err)

		// -- Deep paths ----------------------------------------------------

		//
		// attribute_not_exists
		//

		item = &ddb.WriteItem{
			TableName:                albums,
			ConditionExpression:      "attribute_not_exists(#yy)", // FALSE
			Key:                      patKey,
			ExpressionAttributeNames: test.Alias("#yy", "Year"),
		}
		item.ParseExpressions(pk, sk) // API calls this before store
		h.CondFail(s.DeleteOne(test.Ctx, item))
		h.AssertTables(albums, nil, []test.Row{pat, taylor})

		item = &ddb.WriteItem{
			TableName:           albums,
			ConditionExpression: "attribute_not_exists(foo)", // TRUE
			Key:                 patKey,
		}
		item.ParseExpressions(pk, sk) // API calls this before store
		del, err = s.DeleteOne(test.Ctx, item)
		h.Nil(err, del)
		h.AssertTables(albums, nil, []test.Row{taylor})

		//
		// attribute_type
		//

		item = &ddb.WriteItem{
			TableName:                 albums,
			Key:                       taylorKey,
			ConditionExpression:       "attribute_type(#y, :t)", // FALSE
			ExpressionAttributeValues: ddb.Item{":t": {ddb.S, "S"}},
			ExpressionAttributeNames:  test.Alias("#y", "Year"),
		}
		item.ParseExpressions(pk, sk) // API calls this before store
		h.CondFail(s.DeleteOne(test.Ctx, item))
		h.AssertTables(albums, nil, []test.Row{taylor})

		item = &ddb.WriteItem{
			TableName:                 albums,
			Key:                       taylorKey,
			ConditionExpression:       "attribute_type(Year, :t)", // TRUE
			ExpressionAttributeValues: ddb.Item{":t": {ddb.S, "N"}},
		}
		item.ParseExpressions(pk, sk) // API calls this before store
		wr, err := s.DeleteOne(test.Ctx, item)
		h.Nil(err, wr)
		h.AssertTables(albums, nil, []test.Row{})
	})

	//
	// size(a)
	//

	t.Run("size func", func(t *testing.T) {
		generic := ds.Complex1.TableName
		s := h.Store(generic)

		//
		// string4 (7 chars)
		//

		q := &ddb.Select{
			TableName:              generic,
			KeyConditionExpression: "Id=:a",
			ExpressionAttributeValues: ddb.Item{
				":a": {ddb.S, "every-data-type"},
				":s": {ddb.N, "7"}, // MATCHES
			},
			FilterExpression: "size(aString)=:s",
		}
		q.ParseExpressions(test.GenericPk) // API calls this before store
		got, err := s.Select(test.Ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Items) != 1 {
			t.Errorf("%d rows, expected only 1: %+v", len(got.Items), got)
		}

		// Verity that's ^ not a fluke with size off by 1
		q.ExpressionAttributeValues[":s"] = ddb.Value{ddb.N, "6"}
		q.ParseExpressions(test.GenericPk) // API calls this before store
		got, err = s.Select(test.Ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Items) != 0 {
			t.Errorf("%d rows, expected zero: %+v", len(got.Items), got)
		}

		//
		// binary DQ4KDQsODg8= / 0x0D0E0A0D0B0E0E0F (8 bytes)
		//

		q.FilterExpression = "size(aBinary) = :s"
		q.ExpressionAttributeValues[":s"] = ddb.Value{ddb.N, "8"}
		q.ParseExpressions(test.GenericPk) // API calls this before store
		got, err = s.Select(test.Ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Items) != 1 {
			t.Errorf("%d rows, expected only 1: %+v", len(got.Items), got)
		}

		// Would match base64 value, "DQ4KDQsODg8=", if not converted to bytes
		q.FilterExpression = "size(aBinary) > :s"
		q.ParseExpressions(test.GenericPk) // API calls this before store
		got, err = s.Select(test.Ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Items) != 0 {
			t.Errorf("%d rows, expected zero: %+v", len(got.Items), got)
		}

		//
		// List (3 items), Map (2 items)
		//

		q.FilterExpression = "size(aList) = :s"
		q.ExpressionAttributeValues[":s"] = ddb.Value{ddb.N, "3"}
		q.ParseExpressions(test.GenericPk) // API calls this before store
		got, err = s.Select(test.Ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Items) != 1 {
			t.Errorf("%d rows, expected only 1: %+v", len(got.Items), got)
		}

		q.FilterExpression = "size(aMap) = :s"
		q.ExpressionAttributeValues[":s"] = ddb.Value{ddb.N, "2"}
		q.ParseExpressions(test.GenericPk) // API calls this before store
		got, err = s.Select(test.Ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Items) != 1 {
			t.Errorf("%d rows, expected only 1: %+v", len(got.Items), got)
		}

		//
		// Sets: BS 2, NS 2, SS 1
		//

		sets := [][]string{{"aBinarySet", "2"}, {"aNumberSet", "2"}, {"aStringSet", "1"}}
		for _, set := range sets {
			q.FilterExpression = "size(" + set[0] + ") = :s"
			q.ExpressionAttributeValues[":s"] = ddb.Value{ddb.N, set[1]}
			q.ParseExpressions(test.GenericPk) // API calls this before store
			got, err = s.Select(test.Ctx, q)
			if err != nil {
				t.Fatal(err)
			}
			if len(got.Items) != 1 {
				t.Errorf("%d rows, expected only 1: %+v", len(got.Items), got)
			}
		}
	})

	//
	// begins_with
	//

	t.Run("begins_with func", func(t *testing.T) {
		generic := ds.Complex1.TableName
		s := h.Store(generic)

		q := &ddb.Select{
			TableName:              generic,
			KeyConditionExpression: "Id=:a",
			ExpressionAttributeValues: ddb.Item{
				":a": {ddb.S, "every-data-type"},
				":s": {ddb.S, "string"}, // MATCHES
			},
			FilterExpression: "begins_with(aString, :s)",
		}
		q.ParseExpressions(test.GenericPk) // API calls this before store
		got, err := s.Select(test.Ctx, q)
		h.MatchesN(1, got.Items, err)

		q.ExpressionAttributeValues[":s"] = ddb.Value{ddb.S, "nope"}
		q.ParseExpressions(test.GenericPk) // API calls this before store
		got, err = s.Select(test.Ctx, q)
		h.MatchesN(0, got.Items, err)

		// Negation test: aString does not begin with "nope" (set above),
		// so this _does_ match
		q.FilterExpression = "NOT begins_with(aString, :s)"
		q.ParseExpressions(test.GenericPk) // API calls this before store
		got, err = s.Select(test.Ctx, q)
		h.MatchesN(1, got.Items, err)

		// Double negation test: "NOT NOT" = "", so this longer matches
		q.FilterExpression = "NOT NOT begins_with(aString, :s)"
		q.ParseExpressions(test.GenericPk) // API calls this before store
		got, err = s.Select(test.Ctx, q)
		h.MatchesN(0, got.Items, err)
	})

	t.Run("contains func", func(t *testing.T) {
		generic := ds.Complex1.TableName
		s := h.Store(generic)

		// S
		q := &ddb.Select{
			TableName:              generic,
			KeyConditionExpression: "Id=:a",
			FilterExpression:       "contains(aString, :s)",
			ExpressionAttributeValues: ddb.Item{
				":a": {ddb.S, "every-data-type"},
				":s": {ddb.S, "ring"}, // MATCHES
			},
		}
		q.ParseExpressions(test.GenericPk) // API calls this before store
		got, err := s.Select(test.Ctx, q)
		h.MatchesN(1, got.Items, err)

		// Value is "string4" so the extra "x" on the end makes it NOT match
		q.ExpressionAttributeValues[":s"] = ddb.Value{ddb.S, "string4x"}
		q.ParseExpressions(test.GenericPk) // API calls this before store
		got, err = s.Select(test.Ctx, q)
		h.MatchesN(0, got.Items, err)

		// SS
		q.FilterExpression = "contains(aStringSet, :s)"
		q.ExpressionAttributeValues[":s"] = ddb.Value{ddb.S, "string5"}
		q.ParseExpressions(test.GenericPk) // API calls this before store
		got, err = s.Select(test.Ctx, q)
		h.MatchesN(1, got.Items, err)

		q.ExpressionAttributeValues[":s"] = ddb.Value{ddb.S, "ring"}
		q.ParseExpressions(test.GenericPk) // API calls this before store
		got, err = s.Select(test.Ctx, q)
		h.MatchesN(0, got.Items, err)

		// L ----------------------------------------------------------------
		q.FilterExpression = "contains(aList, :s)"
		q.ExpressionAttributeValues[":s"] = ddb.Value{ddb.S, "string1"}
		q.ParseExpressions(test.GenericPk) // API calls this before store
		got, err = s.Select(test.Ctx, q)
		h.MatchesN(1, got.Items, err)

		// In a list, strings aren't %matches%, it's matching the whole Value,
		// so this does NOT match like an attrib.S would
		q.ExpressionAttributeValues[":s"] = ddb.Value{ddb.S, "ring"}
		q.ParseExpressions(test.GenericPk) // API calls this before store
		got, err = s.Select(test.Ctx, q)
		h.MatchesN(0, got.Items, err)

		// Matching another Value type in the list
		q.ExpressionAttributeValues[":s"] = ddb.Value{ddb.N, "1"}
		q.ParseExpressions(test.GenericPk) // API calls this before store
		got, err = s.Select(test.Ctx, q)
		h.MatchesN(1, got.Items, err)

		q.ExpressionAttributeValues[":s"] = ddb.Value{ddb.N, "2"}
		q.ParseExpressions(test.GenericPk) // API calls this before store
		got, err = s.Select(test.Ctx, q)
		h.MatchesN(0, got.Items, err)
	})
}
