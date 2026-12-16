// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package ddb

import (
	"encoding/json"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	merr "github.com/mlrd-tech/mlrd/errors"
	"github.com/mlrd-tech/mlrd/expr"
	"github.com/mlrd-tech/mlrd/metrics"
)

const (
	W_UNKNOWN byte = iota
	W_PUT
	W_UPD
	W_DEL
)

type WriteItem struct {
	PK        [2]any     `json:"-"` // store.SQL.LockRow
	Item      Item       // PutItem
	Key       Item       // UpdateItem, DeleteItem
	Condition *Condition `json:"-"`
	Update    *Expr      `json:"-"`
	// --
	ExpressionAttributeNames  map[string]string
	ExpressionAttributeValues Item
	AttributeUpdates          map[string]LegacyUpdateAction
	Expected                  map[string]Expected
	ConditionExpression       string
	UpdateExpression          string
	TableName                 string
	ConditionalOperator       string
	ReturnValues              ReturnValue `json:",omitzero"`
	ReturnValuesCCF           ReturnValue `json:"ReturnValuesOnConditionCheckFailure,omitzero"`
	Rec                       bool        `json:"-"`
	SoftDelete                bool        `json:"-"`
	Type                      byte        `json:"-"`
}

func (i *WriteItem) PutItemInput() *dynamodb.PutItemInput {
	return &dynamodb.PutItemInput{
		TableName:                           &i.TableName,
		Item:                                i.Item.AV(),
		ConditionExpression:                 nilstr(&i.ConditionExpression),
		ExpressionAttributeNames:            i.ExpressionAttributeNames,
		ExpressionAttributeValues:           i.ExpressionAttributeValues.AV(),
		ReturnValues:                        ReturnValues(i.ReturnValues),
		ReturnValuesOnConditionCheckFailure: ReturnValuesCCF(i.ReturnValuesCCF),
	}
}

func (i *WriteItem) UpdateItemInput() *dynamodb.UpdateItemInput {
	return &dynamodb.UpdateItemInput{
		TableName:                           &i.TableName,
		Key:                                 i.Key.AV(),
		ConditionExpression:                 nilstr(&i.ConditionExpression),
		ExpressionAttributeNames:            i.ExpressionAttributeNames,
		ExpressionAttributeValues:           i.ExpressionAttributeValues.AV(),
		UpdateExpression:                    nilstr(&i.UpdateExpression),
		ReturnValues:                        ReturnValues(i.ReturnValues),
		ReturnValuesOnConditionCheckFailure: ReturnValuesCCF(i.ReturnValuesCCF),
	}
}

func (i *WriteItem) DeleteItemInput() *dynamodb.DeleteItemInput {
	return &dynamodb.DeleteItemInput{
		TableName:                           &i.TableName,
		Key:                                 i.Key.AV(),
		ConditionExpression:                 nilstr(&i.ConditionExpression),
		ExpressionAttributeNames:            i.ExpressionAttributeNames,
		ExpressionAttributeValues:           i.ExpressionAttributeValues.AV(),
		ReturnValues:                        ReturnValues(i.ReturnValues),
		ReturnValuesOnConditionCheckFailure: ReturnValuesCCF(i.ReturnValuesCCF),
	}
}

// Name implements the NameValue interface.
func (i *WriteItem) Name(t expr.Token) string {
	return RealName(t, i.ExpressionAttributeNames)
}

// Value implements the NamveValue interface.
func (i *WriteItem) Value(t expr.Token) Value {
	return RealValue(t, i.ExpressionAttributeValues)
}

func (i *WriteItem) PkItem() Item {
	if len(i.Key) > 0 {
		return i.Key
	}
	return i.Item
}

func (i *WriteItem) ParseExpressions(pk, sk string) ([]metrics.CounterType, merr.Error) {
	var m []metrics.CounterType

	// Legacy params AttributeUpdates, Expected, and ConditionalOperator
	// can't be mixed with any expression params
	legacyUpdate := len(i.AttributeUpdates) > 0
	legacyCond := len(i.Expected) > 0
	legacy := legacyUpdate || legacyCond || i.ConditionalOperator != ""
	if legacy && i.UpdateExpression != "" {
		return nil, merr.BadRequest(merr.B_INVALID, "", "UpdateExpression cannot be used with AttributeUpdates, Expected, or ConditionalOperator")
	}
	if legacy && i.ConditionExpression != "" {
		return nil, merr.BadRequest(merr.B_INVALID, "", "ConditionExpression cannot be used with AttributeUpdates, Expected, or ConditionalOperator")
	}
	if legacy && len(i.ExpressionAttributeNames) > 0 {
		return nil, merr.BadRequest(merr.B_INVALID, "", "ExpressionAttributeNames cannot be used with AttributeUpdates, Expected, or ConditionalOperator")
	}
	if legacy && len(i.ExpressionAttributeValues) > 0 {
		return nil, merr.BadRequest(merr.B_INVALID, "", "ExpressionAttributeValues cannot be used with AttributeUpdates, Expected, or ConditionalOperator")
	}
	if i.ConditionalOperator != "" && len(i.Expected) < 2 {
		return nil, merr.BadRequest(merr.B_INVALID, "", "ConditionalOperator requires two or more Expected")
	}

	// Legacy params translate to an expresseion, ExpressionAttributeNames,
	// and ExpressionAttributeValues
	if legacyUpdate || legacyCond {
		if i.ExpressionAttributeNames == nil {
			i.ExpressionAttributeNames = map[string]string{}
		}
		if i.ExpressionAttributeValues == nil {
			i.ExpressionAttributeValues = Item{}
		}
	}

	// -- ConditionExpression -----------------------------------------------
	lc := LegacyCond{
		Expected: i.Expected,
		CondOp:   i.ConditionalOperator,
		Names:    i.ExpressionAttributeNames,
		Values:   i.ExpressionAttributeValues,
	}
	var err error
	i.Condition, err = NewCondition(i.ConditionExpression, &lc, i, pk, sk)
	if err != nil {
		return nil, merr.ErrExpr{Type: expr.COND, Err: err}
	}
	if i.Condition != nil && legacyCond {
		m = append(m, metrics.LegacyExprCond)
		i.ConditionExpression = lc.ConditionExpression
		i.Expected = nil
		i.ConditionalOperator = ""
	}

	// -- UpdateExpression --------------------------------------------------
	if legacyUpdate {
		lu := LegacyUpdate{
			Actions: i.AttributeUpdates,
			Names:   i.ExpressionAttributeNames,
			Values:  i.ExpressionAttributeValues,
		}
		if err := lu.Translate(); err != nil {
			return nil, merr.BadRequest(merr.B_INVALID, "", fmt.Sprintf("error translating legacy AttributeUpdates: %s", err))
		}
		i.UpdateExpression = lu.UpdateExpression
	}

	i.Update, err = NewUpdate(i.UpdateExpression, i, pk, sk)
	if err != nil {
		return nil, merr.ErrExpr{Type: expr.UPDATE, Err: err}
	}
	if i.Update != nil && legacyUpdate {
		m = append(m, metrics.LegacyExprUpdate)
		i.AttributeUpdates = nil
	}

	// DDB doesn't allow empty maps for names or values
	if len(i.ExpressionAttributeNames) == 0 {
		i.ExpressionAttributeNames = nil
	}
	if len(i.ExpressionAttributeValues) == 0 {
		i.ExpressionAttributeValues = nil
	}

	// PK is used by SQL methods for LockRow
	pkItem := i.PkItem()
	i.PK[0] = pkItem[pk].Data
	if sk != "" {
		i.PK[1] = pkItem[sk].Data
	}

	return m, nil
}

func (i *WriteItem) Snapshot() bool {
	return i.ReturnValues != NONE || i.ReturnValuesCCF != NONE
}

func (i *WriteItem) SnapshotBefore() bool {
	return i.ReturnValues == ALL_OLD ||
		i.ReturnValues == UPDATED_OLD ||
		i.ReturnValuesCCF == ALL_OLD
}

// --------------------------------------------------------------------------

type WriteItemOutput struct {
	*dynamodb.PutItemOutput
	*dynamodb.UpdateItemOutput
	*dynamodb.DeleteItemOutput
	Attributes Item `json:",omitempty"` // old item on success
	// ConsumedCapacity
	// ItemCollectionMetrics
	// ResultMetadata
}

var WriteItemOK = &WriteItemOutput{}

func (w *WriteItemOutput) MarshalJSON() ([]byte, error) {
	// The 3 embedded structs clobber one another during marshaling because
	// they have the same sub-structs/fields, like ConsumedCapacity. Go JSON
	// ignores the duplicate fields (see pkg.go.dev/encoding/json#Marshal).
	// So custom marshaling and specific structs are needed to isolate the
	// one DDB struct that's set.
	if w.PutItemOutput != nil {
		type p struct {
			*dynamodb.PutItemOutput
			Attributes Item `json:",omitempty"`
		}
		return json.Marshal(p{w.PutItemOutput, w.Attributes})
	}
	if w.UpdateItemOutput != nil {
		type u struct {
			*dynamodb.UpdateItemOutput
			Attributes Item `json:",omitempty"`
		}
		return json.Marshal(u{w.UpdateItemOutput, w.Attributes})
	}
	if w.DeleteItemOutput != nil {
		type d struct {
			*dynamodb.DeleteItemOutput
			Attributes Item `json:",omitempty"`
		}
		return json.Marshal(d{w.DeleteItemOutput, w.Attributes})
	}
	if w.Attributes != nil {
		// This needs `json:",omitempty"` for ALL_OLD snapshots where item
		// didn't exist; DDB returns nothing (no content)
		type r struct {
			Attributes Item `json:",omitempty"`
		}
		return json.Marshal(r{w.Attributes})
	}
	// Normal write response: OK and no snapshots; DDB returns {}
	return []byte{'{', '}'}, nil
}

// --------------------------------------------------------------------------

type Writes = map[string][]BatchWrite

type BatchWriteItemInput struct {
	RequestItems Writes // table => items
	dynamodb.BatchWriteItemInput
	Rec bool `json:"-"`
}

func (i *BatchWriteItemInput) DDB() *dynamodb.BatchWriteItemInput {
	if i.BatchWriteItemInput.RequestItems == nil {
		i.BatchWriteItemInput.RequestItems = map[string][]types.WriteRequest{}
	}
	for tableName, requests := range i.RequestItems {
		dr := make([]types.WriteRequest, len(requests))
		for i, r := range requests {
			if r.Delete != nil {
				dr[i] = types.WriteRequest{
					DeleteRequest: &types.DeleteRequest{Key: r.Delete.Key.AV()},
				}
			} else {
				dr[i] = types.WriteRequest{
					PutRequest: &types.PutRequest{Item: r.Put.Item.AV()},
				}
			}
		}
		i.BatchWriteItemInput.RequestItems[tableName] = dr
	}
	return &i.BatchWriteItemInput
}

type BatchWrite struct {
	Delete *BatchWriteItem `json:"DeleteRequest,omitempty"`
	Put    *BatchWriteItem `json:"PutRequest,omitempty"`
}

func (w BatchWrite) DDB() types.WriteRequest {
	wr := types.WriteRequest{}
	if w.Delete != nil {
		wr.DeleteRequest = &types.DeleteRequest{
			Key: w.Delete.Key.AV(),
		}
	} else {
		wr.PutRequest = &types.PutRequest{
			Item: w.Put.Item.AV(),
		}
	}
	return wr
}

type BatchWriteItem struct {
	Key        Item `json:",omitempty"` // delete
	Item       Item `json:",omitempty"` // put
	SoftDelete bool `json:"-"`
}

type BatchWriteItemOutput struct {
	*dynamodb.BatchWriteItemOutput
	UnprocessedItems Writes
}

func NewBatchWriteItemOutput(v *dynamodb.BatchWriteItemOutput) *BatchWriteItemOutput {
	i := &BatchWriteItemOutput{
		BatchWriteItemOutput: v,
		UnprocessedItems:     map[string][]BatchWrite{},
	}
	for tableName, items := range v.UnprocessedItems {
		redo := make([]BatchWrite, len(items))
		for n := range items {
			if items[n].DeleteRequest != nil {
				redo[n].Delete = &BatchWriteItem{
					Key: NewItem(items[n].DeleteRequest.Key),
				}
			} else {
				redo[n].Put = &BatchWriteItem{
					Item: NewItem(items[n].PutRequest.Item),
				}
			}
		}
		i.UnprocessedItems[tableName] = redo
	}
	return i
}

// nilstr returns nil if s is empty, else returns s. DDB *string parameters
// require nil not "".
func nilstr(s *string) *string {
	if *s == "" {
		return nil
	}
	return s
}
