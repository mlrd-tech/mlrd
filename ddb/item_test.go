// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package ddb_test

import (
	"encoding/json"
	"os"
	"path"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/go-test/deep"

	"github.com/mlrd-tech/mlrd/ddb"
	"github.com/mlrd-tech/mlrd/ff"
	"github.com/mlrd-tech/mlrd/test"
)

var testitem = ddb.Item{
	"Artist": {ddb.S, "Cyndi Lauper"},
	"Title":  {ddb.S, "She's So Unusual"},
	"Year":   {ddb.N, "1983"},
	"Tracks": {
		ddb.SS, []string{
			"Money Changes Everything",
			"Girls Just Want To Have Fun",
			"When You Were Mine",
			"Time After Time",
		},
	},
	"Meta": {
		ddb.M, ddb.Item{
			"Label":    ddb.Value{ddb.S, "Portrait"},
			"Producer": ddb.Value{ddb.S, "Rick Chertoff"},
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
	"L1": {
		ddb.M, ddb.Item{
			"L2": ddb.Value{
				ddb.M, ddb.Item{
					"L3": ddb.Value{ddb.S, "L3value"},
					"list": ddb.Value{ // reserved word
						ddb.L, []ddb.Value{
							{ddb.S, "val0"},
							{ddb.S, "val1"},
						},
					},
				},
			},
		},
	},
	"alist": {
		ddb.L, []ddb.Value{
			{ddb.S, "v0"},
			{ddb.S, "v1"},
			{ddb.S, "v2"},
		},
	},
	"sublist": {
		ddb.L, []ddb.Value{
			{ddb.S, "s0"},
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
}

func TestItem_AVDecoding(t *testing.T) {
	bytes, err := os.ReadFile(path.Join(test.Dir, "items", "every-data-type.json"))
	if err != nil {
		t.Fatal(err)
	}
	var item ddb.Item
	if err := json.Unmarshal(bytes, &item); err != nil {
		t.Fatal(err)
	}

	bytes1 := []byte{0xc, 0x0, 0xc, 0x0, 0xc, 0xf, 0xf, 0xf}
	bytes2 := []byte{0xd, 0xe, 0xa, 0xd, 0xb, 0xe, 0xe, 0xf}

	// t.Logf("%#v\n", item)
	got := item.AV()

	expect := map[string]types.AttributeValue{
		"aBinary":    &types.AttributeValueMemberB{Value: bytes2},
		"aBinarySet": &types.AttributeValueMemberBS{Value: [][]byte{bytes1, bytes2}},
		"aBoolTrue":  &types.AttributeValueMemberBOOL{Value: true},
		"aList": &types.AttributeValueMemberL{Value: []types.AttributeValue{
			&types.AttributeValueMemberS{Value: "string1"},
			&types.AttributeValueMemberN{Value: "1"},
			&types.AttributeValueMemberL{Value: []types.AttributeValue{
				&types.AttributeValueMemberS{Value: "string2"},
				&types.AttributeValueMemberN{Value: "2"},
			}},
		}},
		"aMap": &types.AttributeValueMemberM{
			Value: map[string]types.AttributeValue{
				"val1": &types.AttributeValueMemberS{Value: "string3"},
				"val2": &types.AttributeValueMemberM{Value: map[string]types.AttributeValue{
					"val3": &types.AttributeValueMemberN{Value: "3"},
				}},
			},
		},
		"aString":    &types.AttributeValueMemberS{Value: "string5"},
		"aStringSet": &types.AttributeValueMemberSS{Value: []string{"string6"}},
		"aNumber":    &types.AttributeValueMemberN{Value: "4"},
		"aNumberSet": &types.AttributeValueMemberNS{Value: []string{"5", "6"}},
		"aNull":      &types.AttributeValueMemberNULL{Value: true},
	}
	if diff := deep.Equal(got, expect); diff != nil {
		t.Error(diff)
	}

	item2 := ddb.NewItem(got)
	if diff := deep.Equal(item2, item); diff != nil {
		t.Error(diff)
	}
}

func TestValue(t *testing.T) {
	type testcase struct {
		in  ddb.Value
		out string
	}
	testcases := []testcase{
		{
			ddb.Value{ddb.S, "foo"},
			`{"S":"foo"}`,
		},
		{
			ddb.Value{ddb.SS, ddb.Set{"a": 0, "b": 0}},
			`{"SS":{"a":0,"b":0}}`,
		},
	}
	for _, tc := range testcases {
		got, err := tc.in.MarshalJSON()
		if err != nil {
			t.Errorf("%v error: %v", tc.in, err)
		}
		if string(got) != tc.out {
			t.Errorf("%v got '%s' expected '%s'", tc.in, string(got), tc.out)
		}
	}
}

func TestConvertSets(t *testing.T) {
	item := ddb.Item{
		"foo": ddb.Value{ddb.S, "foo"},
		"set": ddb.Value{ddb.L, []ddb.Value{
			{ddb.SS, ddb.Set{"a": 0, "b": 0}},
		}},
	}
	item.ConvertSets() // used to panic on set in list
}

func TestInvalidItem(t *testing.T) {
	invalid := [][]byte{
		[]byte(`{1}`),
		[]byte(`{"S"}`),
		[]byte(`{"a":{"x":"x"}}`),              // invalid code
		[]byte(`{"a":{"M":{1}}}`),              // M not a map
		[]byte(`{"a":{"M": {"a": "x"}}}`),      // M not a map
		[]byte(`{"a":{"S":"a","N":"1"}}`),      // two values
		[]byte(`{"a":{"L":["x"]}}`),            // bad List value
		[]byte(`{"a":{"M": {"a": {"S": 7}}}}`), // bad nested String
		[]byte(`{"a":{"SS": [1]}}`),            // bad SS value
		[]byte(`{"a":{"NS": ["hi"]}}`),         // bad NS value
		[]byte(`{"a":{"SS": []}}`),             // empty SS
		[]byte(`{"a":{"NS": []}}`),             // empty NS
		[]byte(`{"a":{"BS": []}}`),             // empty BS
	}

	for _, b := range invalid {
		var item ddb.Item
		err := json.Unmarshal(b, &item)
		if err == nil {
			t.Error("should error", string(b))
		}
	}

	tbldef := &ddb.Table{
		TableName: "test",
		PrimaryKey: &ddb.Index{
			PartitionKey: "S,Artist",
			SortKey:      "S,Title",
		},
	}
	test.Nil(t, tbldef.Finalize(ff.Set{}))
	item := ddb.Item{"Artist": ddb.Value{ddb.N, "1"}}
	err := item.Validate(tbldef.KeyCodes)
	if err == nil {
		t.Errorf("no error on invalid key code")
	}
}
