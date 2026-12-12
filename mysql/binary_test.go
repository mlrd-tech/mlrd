// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package mysql_test

import (
	"encoding/json"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb"

	"github.com/mlrd-tech/mlrd/ddb"
	"github.com/mlrd-tech/mlrd/test"
	"github.com/mlrd-tech/mlrd/test/dataset"
)

func Test_Binary(t *testing.T) {
	h := &test.Harness{
		Test:      t,
		StoreTest: true,
	}
	h.Init(dataset.Devices)

	ds := dataset.Devices
	devices := ds.TableName
	allDevices := dataset.Devices.Rows
	s := h.Store(devices)
	input := &ddb.WriteItem{
		TableName: devices,
		Item:      allDevices[0].Item,
	}

	h.OK(s.InsertOne(t.Context(), input))
	_, tbl := h.TestTable(devices)
	cfg := h.TableConfig(devices)

	// B values in KEYS are real []byte
	var pkHex, skHex, chkHex string
	var j json.RawMessage
	err := h.DB.QueryRowContext(t.Context(), "select hex(pk), hex(sk), hex(_checksum), item from "+tbl.Name).Scan(&pkHex, &skHex, &chkHex, &j)
	h.Nil(err)
	if pkHex != "1F1294AA" {
		t.Errorf("pk hex = %s, expected 1F1294AA", pkHex)
	}
	if skHex != "1F1294AAE000A9FF" {
		t.Errorf("sk hex = %s, expected 1F1294AAE000A9FF", skHex)
	}
	if chkHex != "EEEEAAAAC000A9FFA14530122000" {
		t.Errorf("checksum key hex = %s, expected EEEEAAAAC000A9FFA14530122000", chkHex)
	}

	// B values are stored as base64 in the item
	gotItem := ddb.Item{}
	h.Nil(json.Unmarshal(j, &gotItem))
	h.Equal(gotItem, input.Item)

	// -- Get item by Binary key --------------------------------------------

	key := ddb.Item{
		ds.PkAttrib: allDevices[0].Item[ds.PkAttrib],
		ds.SkAttrib: allDevices[0].Item[ds.SkAttrib],
	}
	getInput := &ddb.GetItemInput{
		GetItemInput: dynamodb.GetItemInput{
			TableName: &devices,
		},
		Key: key,
	}
	gotItem, err = s.GetOne(t.Context(), getInput)
	h.Nil(err)
	h.Equal(gotItem, input.Item)

	// -- Key cond

	sq := &ddb.Select{
		TableName:              devices,
		KeyConditionExpression: "deviceId = :id",
		ExpressionAttributeValues: ddb.Item{
			":id": ddb.Value{ddb.B, "HxKUqg=="},
		},
	}
	_, err = sq.ParseExpressions(cfg.DDB.PrimaryKey)
	h.Nil(err)
	res, err := s.Select(t.Context(), sq)
	h.Nil(err)
	if len(res.Items) != 1 {
		t.Fatalf("[1] %d items from Query, expected 1", len(res.Items))
	}

	sq.KeyConditionExpression = ":id=deviceId"
	_, err = sq.ParseExpressions(cfg.DDB.PrimaryKey)
	h.Nil(err)
	res, err = s.Select(t.Context(), sq)
	h.Nil(err)
	if len(res.Items) != 1 {
		t.Fatalf("[2] %d items from Query, expected 1", len(res.Items))
	}
}
