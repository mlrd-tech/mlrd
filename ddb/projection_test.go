// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package ddb_test

import (
	"testing"

	"github.com/go-test/deep"

	"github.com/mlrd-tech/mlrd/ddb"
	"github.com/mlrd-tech/mlrd/test"
	"github.com/mlrd-tech/mlrd/test/dataset"
)

/*
	[1] Simulated SQL column values must be correct. See testitem def and
	remember that in standard JSON, it's like {"L": [{"S": "s2"}]} _not_
	DDB JSON format. Also, key columns are real values, so Artist comes from
	SQL as `Madonna` not ddb.Value pair `{"S":"Madonna"}`--that's because
	key col vals are typed by defintion, so the type code (S, N, B) isn't
	needed, only the value is stored in the SQL column.
*/

func TestProjection(t *testing.T) {
	ddb.MarshalZeroValues = true
	ddb.MarshalQCodes = true
	defer func() {
		ddb.MarshalZeroValues = true
		ddb.MarshalQCodes = false
	}()

	c := test.MockIndexer{
		"Artist": ddb.Value{ddb.S, "pk"},
		"Title":  ddb.Value{ddb.S, "sk"},
	}
	type testcase struct {
		in ddb.Item
		p  string
		// --
		projItem ddb.Item // Project
		// --
		prepItem  ddb.Item // Prepare
		jq        string
		colValues []any // simulate column values from SQL--see [1] above
	}
	testcases := []testcase{
		{
			testitem, "Artist",
			ddb.Item{
				"Artist": {ddb.S, "Cyndi Lauper"},
			},
			ddb.Item{},
			"pk v0",
			[]any{`Cyndi Lauper`},
		},

		{
			testitem, "Artist, Title",
			ddb.Item{
				"Artist": {ddb.S, "Cyndi Lauper"},
				"Title":  {ddb.S, "She's So Unusual"},
			},
			ddb.Item{},
			"pk v0, sk v1",
			[]any{`Cyndi Lauper`, `She's So Unusual`},
		},

		{
			testitem, "Meta.Label",
			ddb.Item{
				"Meta": {
					ddb.M, ddb.Item{
						"Label": ddb.Value{ddb.S, "Portrait"},
					},
				},
			},
			ddb.Item{"Meta": ddb.Value{ddb.QM, ddb.Item{}}},
			`item->'$."Meta".M."Label"' v0`,
			[]any{`{"S": "Portrait"}`},
		},

		{
			testitem, "L1.L2.#list[1]",
			ddb.Item{
				"L1": {
					ddb.M, ddb.Item{
						"L2": ddb.Value{
							ddb.M, ddb.Item{
								"list": ddb.Value{
									ddb.L, []ddb.Value{
										{ddb.S, "val1"},
									},
								},
							},
						},
					},
				},
			},
			ddb.Item{
				"L1": {
					ddb.QM, ddb.Item{
						"L2": ddb.Value{
							ddb.QM, ddb.Item{
								"list": ddb.Value{
									ddb.QL, []ddb.Value{ddb.Zero},
								},
							},
						},
					},
				},
			},
			`item->'$."L1".M."L2".M."list".L[1]' v0`,
			[]any{`{"S": "val1"}`},
		},

		{
			testitem, "Meta.Released[0].US",
			ddb.Item{
				"Meta": {
					ddb.M, ddb.Item{
						"Released": ddb.Value{
							ddb.L, []ddb.Value{
								{
									ddb.M, ddb.Item{
										"US": ddb.Value{ddb.S, "yes"},
									},
								},
							},
						},
					},
				},
			},
			ddb.Item{
				"Meta": {
					ddb.QM, ddb.Item{
						"Released": ddb.Value{
							ddb.QL, []ddb.Value{
								{
									ddb.QM, ddb.Item{},
								},
							},
						},
					},
				},
			},
			`item->'$."Meta".M."Released".L[0].M."US"' v0`,
			[]any{`{"S": "yes"}`},
		},

		{
			testitem, "Meta.Released[0].US,Meta.Released[0].CA",
			ddb.Item{
				"Meta": {
					ddb.M, ddb.Item{
						"Released": ddb.Value{
							ddb.L, []ddb.Value{
								{
									ddb.M, ddb.Item{
										"US": ddb.Value{ddb.S, "yes"},
										"CA": ddb.Value{ddb.S, "yes"},
									},
								},
							},
						},
					},
				},
			},
			ddb.Item{
				"Meta": {
					ddb.QM, ddb.Item{
						"Released": ddb.Value{
							ddb.QL, []ddb.Value{
								{
									ddb.QM, ddb.Item{},
								},
							},
						},
					},
				},
			},
			`item->'$."Meta".M."Released".L[0].M."US"' v0, item->'$."Meta".M."Released".L[0].M."CA"' v1`,
			[]any{`{"S": "yes"}`, `{"S": "yes"}`},
		},

		{
			testitem, "alist[1]",
			ddb.Item{
				"alist": ddb.Value{
					ddb.L, []ddb.Value{{ddb.S, "v1"}},
				},
			},
			ddb.Item{
				"alist": ddb.Value{ddb.QL, []ddb.Value{ddb.Zero}},
			},
			`item->'$."alist".L[1]' v0`,
			[]any{`{"S": "v1"}`},
		},

		{
			testitem, "alist[0],alist[2]",
			ddb.Item{
				"alist": ddb.Value{
					ddb.L, []ddb.Value{
						{ddb.S, "v0"},
						{ddb.S, "v2"},
					},
				},
			},
			ddb.Item{
				"alist": ddb.Value{
					ddb.QL, []ddb.Value{ddb.Zero, ddb.Zero},
				},
			},
			`item->'$."alist".L[0]' v0, item->'$."alist".L[2]' v1`,
			[]any{`{"S": "v0"}`, `{"S": "v2"}`},
		},

		{
			testitem, "alist[0],alist[4]", // [4] doesn't exist
			ddb.Item{
				"alist": ddb.Value{
					ddb.L, []ddb.Value{{ddb.S, "v0"}},
				},
			},
			ddb.Item{
				"alist": ddb.Value{
					ddb.QL, []ddb.Value{ddb.Zero, ddb.Zero},
				},
			},
			`item->'$."alist".L[0]' v0, item->'$."alist".L[4]' v1`,
			[]any{`{"S": "v0"}`, nil},
		},

		{
			// I think original idea was that "NotFound" doesn't exist in the
			// test item, so it shouldn't be projected, but that's not how
			// projections really work in DDB. Unlike SQL where "SELECT foo"
			// causes an error if the table does not have column "foo", in DDB
			// there's no schema, so one can select (i.e. project) any
			// attributes, and if they exist in the item they're returned, else
			// they're silently ignored.
			testitem, "NotFound",
			ddb.Item{},
			ddb.Item{},
			`item->'$."NotFound"' v0`,
			nil,
		},

		{
			testitem, "sublist[1][1][0]",
			ddb.Item{
				"sublist": ddb.Value{
					ddb.L, []ddb.Value{
						{
							ddb.L, []ddb.Value{
								{
									ddb.L, []ddb.Value{
										{ddb.S, "s2"},
									},
								},
							},
						},
					},
				},
			},
			ddb.Item{
				"sublist": ddb.Value{
					ddb.QL, []ddb.Value{
						{
							ddb.QL, []ddb.Value{
								{
									ddb.QL, []ddb.Value{ddb.Zero},
								},
							},
						},
					},
				},
			},
			`item->'$."sublist".L[1].L[1].L[0]' v0`,
			[]any{`{"S": "s2"}`},
		},

		{
			testitem, "sublist[1][0], sublist[1][1]",
			ddb.Item{
				"sublist": ddb.Value{
					ddb.L, []ddb.Value{
						{
							ddb.L, []ddb.Value{
								{ddb.S, "s1"},
								{
									ddb.L, []ddb.Value{
										{ddb.S, "s2"},
									},
								},
							},
						},
					},
				},
			},
			ddb.Item{
				"sublist": ddb.Value{
					ddb.QL, []ddb.Value{
						{
							ddb.QL, []ddb.Value{
								ddb.Zero, // "s1"
								ddb.Zero, // ["s2"]
							},
						},
					},
				},
			},
			`item->'$."sublist".L[1].L[0]' v0, item->'$."sublist".L[1].L[1]' v1`,
			[]any{
				`{"S": "s1"}`,
				`{"L": [{"S": "s2"}]}`,
			},
		},

		{
			ddb.Item{
				"a": ddb.Value{ddb.QM, ddb.Item{
					"b": ddb.Value{
						ddb.L, []ddb.Value{
							{ddb.S, "q"},
							{ddb.S, "r"},
						},
					},
				}},
				"ab": ddb.Value{ddb.L, []ddb.Value{
					{ddb.S, "s"},
					{ddb.S, "t"},
				}},
			},
			"a.b[0], ab[1]",
			ddb.Item{
				"a": ddb.Value{ddb.M, ddb.Item{
					"b": ddb.Value{ddb.L, []ddb.Value{{ddb.S, "q"}}},
				}},
				"ab": ddb.Value{ddb.L, []ddb.Value{{ddb.S, "t"}}},
			},
			ddb.Item{
				"a": ddb.Value{ddb.QM, ddb.Item{
					"b": ddb.Value{
						ddb.QL, []ddb.Value{ddb.Zero}, // q
					},
				}},
				"ab": ddb.Value{ddb.QL, []ddb.Value{ddb.Zero}}, // t
			},
			`item->'$."a".M."b".L[0]' v0, item->'$."ab".L[1]' v1`,
			[]any{`{"S":"q"}`, `{"S":"t"}`},
		},

		{
			ddb.Item{
				"not.ideal": ddb.Value{ddb.S, "bleh"},
			},
			"#dotname",
			ddb.Item{
				"not.ideal": ddb.Value{ddb.S, "bleh"},
			},
			ddb.Item{},
			`item->'$."not.ideal"' v0`,
			[]any{`{"S":"bleh"}`},
		},

		{
			ddb.Item{
				"x": ddb.Value{ddb.S, "xVal"},
				"a": ddb.Value{ddb.QM, ddb.Item{
					"b": ddb.Value{ddb.S, "abVal"},
					"c": ddb.Value{ddb.S, "acVal"},
				}},
			},
			"x, a.b, a.c",
			ddb.Item{
				"x": ddb.Value{ddb.S, "xVal"},
				"a": ddb.Value{ddb.M, ddb.Item{
					"b": ddb.Value{ddb.S, "abVal"},
					"c": ddb.Value{ddb.S, "acVal"},
				}},
			},
			ddb.Item{
				"a": ddb.Value{ddb.QM, ddb.Item{}},
			},
			`item->'$."x"' v0, item->'$."a".M."b"' v1, item->'$."a".M."c"' v2`,
			[]any{`{"S":"xVal"}`, `{"S":"abVal"}`, `{"S":"acVal"}`},
		},

		{
			testitem, "Title.x", // invalid but shouldn't panic
			ddb.Item{},
			ddb.Item{"Title": {ddb.QM, ddb.Item{}}},
			`item->'$."Title".M."x"' v0`,
			nil,
		},
		{
			testitem, "sublist[0].x", // invalid but shouldn't panic
			ddb.Item{},
			ddb.Item{"sublist": {ddb.QL, []ddb.Value{{ddb.QM, ddb.Item{}}}}},
			`item->'$."sublist".L[0].M."x"' v0`,
			nil,
		},
	}
	aliases := test.MockAliases{
		Attribs: test.Alias("#dotname", "not.ideal", "#list", "list"),
	}
	for _, tc := range testcases {
		t.Run(tc.p, func(t *testing.T) {
			proj, _, err := ddb.NewProjection(&tc.p, nil, aliases)
			test.Nil(t, err)
			proj.Index = test.AlbumsPk

			// Project full item to have only projected attributes ----------
			gotProj := ddb.Item{}
			proj.Project(tc.in, gotProj)
			test.Dump(t, "Project", gotProj)
			if diff := deep.Equal(gotProj, tc.projItem); diff != nil {
				t.Error("Project", diff)
			}

			// Prepare for SQL projection -----------------------------------

			// Recreate projection because Project mutates the list map,
			// list map
			proj, _, err = ddb.NewProjection(&tc.p, nil, aliases)
			test.Nil(t, err)
			proj.Index = test.AlbumsPk

			gotPrep := ddb.Item{}
			gotjq, gotvs, err := proj.Prepare(gotPrep, c)
			test.Dump(t, "Prepare", gotPrep)
			if err != nil {
				t.Errorf("Prepare: %v", err)
			}
			if diff := deep.Equal(gotPrep, tc.prepItem); diff != nil {
				t.Errorf("Prepare: %v", diff)
			}
			if gotjq != tc.jq {
				t.Errorf("Prepare: '%s' != '%s'", gotjq, tc.jq)
			}

			// Scan values into prepared and it should equal the projected
			if len(tc.colValues) > 0 {
				if len(gotvs) != len(tc.colValues) {
					t.Fatalf("Prepare: got %d value scanners, expected %d", len(gotvs), len(tc.colValues))
				}
				for i := range tc.colValues {
					var v any
					if s, ok := tc.colValues[i].(string); ok {
						v = []byte(s)
					} else {
						v = tc.colValues[i]
					}
					gotvs[i].Scan(v)
				}
				gotPrep.Prune()
				if diff := deep.Equal(gotPrep, gotProj); diff != nil {
					t.Errorf("Prepared != Projected: %v", diff)
				}
			}
		})
	}
}

func TestProjection_ListChallenges(t *testing.T) {
	ddb.MarshalZeroValues = true
	ddb.MarshalQCodes = true
	defer func() {
		ddb.MarshalZeroValues = true
		ddb.MarshalQCodes = false
	}()

	ds := dataset.ListChallenge1

	// b[0] is _not_ the same in both paths despite being same segment,
	// attribute name, and list index [0]. The preceding path prefix, a[?],
	// is different, which leads to different path values despite those
	// segments looking identical.
	p := "a[0].b[0], a[1].b[0]"
	vals := []any{
		`{"S": "x1"}`, // a[0].b[0]
		`{"S": "x2"}`, // a[1].b[0]
	}

	proj, _, err := ddb.NewProjection(&p, nil, test.NoAliases)
	test.Nil(t, err)

	lc1 := test.GetRow(ds, "Id", "lc1").Clone()
	delete(lc1.Item, "Id")
	delete(lc1.Item, "tags")

	// Project full item to have only projected attributes ----------
	gotProj := ddb.Item{}
	proj.Project(lc1.Item, gotProj)
	test.Dump(t, "Project", gotProj)
	if diff := deep.Equal(gotProj, lc1.Item); diff != nil {
		t.Error("Project", diff)
	}

	// Prepare for SQL projection -----------------------------------

	// Recreate projection because Project mutates the list map
	proj, _, err = ddb.NewProjection(&p, nil, test.NoAliases)
	test.Nil(t, err)

	gotPrep := ddb.Item{}
	_, vs, err := proj.Prepare(gotPrep, test.MockIndexer{})
	test.Dump(t, "Prepare", gotPrep)
	if err != nil {
		t.Errorf("Prepare: %v", err)
	}
	for i := range vals {
		var v any
		if s, ok := vals[i].(string); ok {
			v = []byte(s)
		} else {
			v = vals[i]
		}
		vs[i].Scan(v)
	}
	gotPrep.Prune()
	if diff := deep.Equal(gotPrep, lc1.Item); diff != nil {
		t.Errorf("Prepared != Projected: %v", diff)
	}
}

func Test_Invalid_Paths(t *testing.T) {
	// Attributes can be virutally anything but these don't work as literals,
	// they must be passed as alias
	badPaths := []string{
		"a..b",
		"a.[0]",
		"[0]",
		"a[0].[1]",
		"a]",
		"Year",
	}
	for _, bad := range badPaths {
		_, _, err := ddb.NewProjection(&bad, nil, test.NoAliases)
		if err == nil {
			t.Error(bad, "should error")
		}
	}
}

func Test_BatchItems_Legacy_Attributes(t *testing.T) {
	b := &ddb.BatchItems{
		AttributesToGet: []string{"a", "Year"},
	}
	legacy, err := b.ParseProjection()
	test.Nil(t, err)
	if legacy != true {
		t.Errorf("legacy = false, expected true")
	}
	if b.AttributesToGet != nil {
		t.Errorf("AttributesToGet not nill, expected nil")
	}
	if b.ProjectionExpression == nil || *b.ProjectionExpression != "a,#a1" {
		t.Errorf("ProjectionExpress = '%v', expected 'a, b'", *b.ProjectionExpression)
	}
	if b.ExpressionAttributeNames == nil {
		t.Errorf("ExpressionAttributeNames nil, expected non-nil map")
	}
}
