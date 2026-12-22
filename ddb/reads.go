// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package ddb

import (
	"fmt"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	merr "github.com/mlrd-tech/mlrd/errors"
	"github.com/mlrd-tech/mlrd/expr"
	"github.com/mlrd-tech/mlrd/metrics"
)

type GetItemInput struct {
	Key Item
	// --
	Projection         *Projection         `json:"-"`
	DeferredProjection *DeferredProjection `json:"-"`
	dynamodb.GetItemInput
	Rec bool `json:"-"`
}

var (
	_ NameValue = &GetItemInput{}
	_ Projector = &GetItemInput{}
)

func (i *GetItemInput) DDB() *dynamodb.GetItemInput {
	i.GetItemInput.Key = i.Key.AV()
	return &i.GetItemInput
}

func (i *GetItemInput) Name(t expr.Token) string {
	return RealName(t, i.ExpressionAttributeNames)
}

func (i *GetItemInput) Value(t expr.Token) Value {
	return Zero
}

func (i *GetItemInput) P() (**string, **Projection, **DeferredProjection, *map[string]string) {
	return &i.ProjectionExpression,
		&i.Projection,
		&i.DeferredProjection,
		&i.ExpressionAttributeNames
}

func (i *GetItemInput) Aliases() map[string]string {
	return i.ExpressionAttributeNames
}

func (i *GetItemInput) ParseProjection() (bool, merr.Error) {
	p, lt, err := NewProjection(i.ProjectionExpression, i.AttributesToGet, i)
	if err != nil {
		return false, merr.ErrExpr{Type: expr.PROJ, Expr: str(i.ProjectionExpression), Err: err}
	}
	if p != nil {
		i.Projection = p
		if lt != nil { // legacy translation
			i.ProjectionExpression = lt.P
			i.ExpressionAttributeNames = lt.Names
			i.AttributesToGet = nil
		}
	}
	return lt != nil, nil
}

type GetItemOutput struct {
	*dynamodb.GetItemOutput
	Item Item `json:",omitempty"`
}

// --------------------------------------------------------------------------

type BatchGetItemInput struct {
	RequestItems map[string]*BatchItems // table name => items
	Rec          bool                   `json:"-"`
}

func (i *BatchGetItemInput) DDB() *dynamodb.BatchGetItemInput {
	b := &dynamodb.BatchGetItemInput{
		RequestItems: map[string]types.KeysAndAttributes{},
	}
	for tableName, batchItems := range i.RequestItems {
		b.RequestItems[tableName] = batchItems.DDB()
	}
	return b
}

type BatchItems struct {
	ConsistentRead           *bool
	ExpressionAttributeNames map[string]string
	ProjectionExpression     *string
	// --
	Projection         *Projection         `json:"-"`
	DeferredProjection *DeferredProjection `json:"-"`
	Keys               []Item
	AttributesToGet    []string
	Rec                bool `json:"-"`
	Read2              byte `json:"-"`
}

var (
	_ NameValue = &BatchItems{}
	_ Projector = &BatchItems{}
)

func (i *BatchItems) Name(t expr.Token) string { return RealName(t, i.ExpressionAttributeNames) }
func (i *BatchItems) Value(t expr.Token) Value { return Zero }

func (i *BatchItems) P() (**string, **Projection, **DeferredProjection, *map[string]string) {
	return &i.ProjectionExpression,
		&i.Projection,
		&i.DeferredProjection,
		&i.ExpressionAttributeNames
}

func (i *BatchItems) Aliases() map[string]string {
	return i.ExpressionAttributeNames
}

func (i *BatchItems) ParseProjection() (bool, merr.Error) {
	p, lt, err := NewProjection(i.ProjectionExpression, i.AttributesToGet, i)
	if err != nil {
		return false, merr.ErrExpr{Type: expr.PROJ, Expr: str(i.ProjectionExpression), Err: err}
	}
	if p != nil {
		i.Projection = p
		// Because items can be re-fetched (unprocessed/redo), this one
		// might be sent back to client, so clear legacy params and set
		// projection expression.
		if lt != nil { // legacy translation
			i.ProjectionExpression = lt.P
			i.ExpressionAttributeNames = lt.Names
			i.AttributesToGet = nil
		}
	}
	return lt != nil, nil
}

func (i *BatchItems) DDB() types.KeysAndAttributes {
	// AttributesToGet not included because ParseProjection removes it after
	// translated to ProjectionExpression
	k := types.KeysAndAttributes{
		Keys:                     make([]map[string]types.AttributeValue, len(i.Keys)),
		ProjectionExpression:     i.ProjectionExpression,
		ExpressionAttributeNames: i.ExpressionAttributeNames,
		ConsistentRead:           i.ConsistentRead,
	}
	for n := range i.Keys {
		k.Keys[n] = i.Keys[n].AV()
	}
	return k
}

type BatchGetItemOutput struct {
	*dynamodb.BatchGetItemOutput
	Responses       map[string][]Item
	UnprocessedKeys map[string]*BatchItems
}

func NewBatchGetItemOutput(v *dynamodb.BatchGetItemOutput) *BatchGetItemOutput {
	i := &BatchGetItemOutput{
		BatchGetItemOutput: v,
		Responses:          map[string][]Item{},
		UnprocessedKeys:    map[string]*BatchItems{},
	}
	for tableName, items := range v.Responses {
		res := make([]Item, len(items))
		for n := range items {
			res[n] = NewItem(items[n])
		}
		i.Responses[tableName] = res
	}
	for tableName, items := range v.UnprocessedKeys {
		redo := make([]Item, len(items.Keys))
		for n := range items.Keys {
			redo[n] = NewItem(items.Keys[n])
		}
		i.UnprocessedKeys[tableName] = &BatchItems{
			Keys:                     redo,
			ConsistentRead:           items.ConsistentRead,
			ExpressionAttributeNames: items.ExpressionAttributeNames,
			ProjectionExpression:     items.ProjectionExpression,
		}
	}
	return i
}

// --------------------------------------------------------------------------
// Query and Scan unified
// --------------------------------------------------------------------------

func asInt32(n int) (limit *int32) {
	if n > 0 {
		limit = new(int32)
		*limit = int32(n)
	}
	return limit
}

// Select
type Select struct { // betteralign:ignore
	ExpressionAttributeNames  map[string]string
	ExpressionAttributeValues Item
	FilterExpression          string
	IndexName                 string
	KeyConditionExpression    string // Query
	ProjectionExpression      *string
	Select                    string // attributes to return
	TableName                 string
	ExclusiveStartKey         Item

	Limit         int
	Segment       *int32 // Scan
	TotalSegments *int32 // Scan

	ConsistentRead         *bool
	ScanIndexForward       *bool // Query, default TRUE (nil)
	ReturnConsumedCapacity string

	// Legacy
	AttributesToGet     []string            // -> ProjectionExpression
	KeyConditions       map[string]Expected // -> KeyCondExpression
	ConditionalOperator string              // -> FilterExpression
	QueryFilter         map[string]Expected // -> FilterExpression
	ScanFilter          map[string]Expected // -> FilterExpression
	// --
	Scan               bool
	Filter             *Expr               `json:"-"`
	KeyCond            *Expr               `json:"-"`
	Projection         *Projection         `json:"-"`
	DeferredProjection *DeferredProjection `json:"-"`
	Rec                bool                `json:"-"`
}

var (
	_ NameValue = &Select{}
	_ Projector = &Select{}
)

func (i *Select) ParseExpressions(idx *Index) ([]metrics.CounterType, merr.Error) {
	m := make([]metrics.CounterType, 0, 3)

	// Legacy params can't be mixed with expression params except
	// KeyConditions, which only can't be mixed with KeyConditionExpression
	legacyKeyCond := len(i.KeyConditions) > 0
	legacyFilter := len(i.ScanFilter) > 0 || len(i.QueryFilter) > 0
	legacy := legacyFilter || len(i.AttributesToGet) > 0 || i.ConditionalOperator != ""
	keyExpr := i.KeyConditionExpression != ""
	filterExpr := i.FilterExpression != ""
	projExpr := i.ProjectionExpression != nil && *i.ProjectionExpression != ""
	if legacyKeyCond && keyExpr {
		return nil, merr.BadRequest(merr.B_INVALID, "", "KeyConditionExpression cannot be used with KeyConditions")
	}
	if legacy {
		if keyExpr {
			return nil, merr.BadRequest(merr.B_INVALID, "", "KeyConditionExpression cannot be used with QueryFilter, ScanFilter, AttributesToGet, or ConditionalOperator")
		}
		if filterExpr {
			return nil, merr.BadRequest(merr.B_INVALID, "", "FilterExpression cannot be used with QueryFilter, ScanFilter, AttributesToGet, or ConditionalOperator")
		}
		if projExpr {
			return nil, merr.BadRequest(merr.B_INVALID, "", "ProjectionExpression cannot be used with QueryFilter, ScanFilter, AttributesToGet, or ConditionalOperator")
		}
	}
	noExpr := !keyExpr && !filterExpr && !projExpr
	if (legacy || legacyKeyCond) && noExpr && len(i.ExpressionAttributeNames) > 0 {
		return nil, merr.BadRequest(merr.B_INVALID, "", "ExpressionAttributeNames can only be used with expressions")
	}
	if (legacy || legacyKeyCond) && noExpr && len(i.ExpressionAttributeValues) > 0 {
		return nil, merr.BadRequest(merr.B_INVALID, "", "ExpressionAttributeValues can only be used with expressions")
	}

	// A legacy filter needs at least 2 expected conditions, else CondOperator
	// shouldn't be set
	filterLen := len(i.QueryFilter)
	if i.Scan {
		filterLen = len(i.ScanFilter)
	}
	if i.ConditionalOperator != "" && filterLen < 2 {
		return nil, merr.BadRequest(merr.B_INVALID, "", "ConditionalOperator requires two or more QueryFilter or ScanFilter")
	}

	// Projection
	p, lt, err := NewProjection(i.ProjectionExpression, i.AttributesToGet, i)
	if err != nil {
		return nil, merr.ErrExpr{Type: expr.PROJ, Expr: str(i.ProjectionExpression), Err: err}
	}
	if p != nil {
		i.Projection = p
		i.Projection.Index = idx
		if lt != nil { // legacy translation
			i.ProjectionExpression = lt.P
			i.ExpressionAttributeNames = lt.Names
			i.AttributesToGet = nil
			m = append(m, metrics.LegacyExprProjection)
		}
	}

	if legacyKeyCond || legacyFilter {
		if i.ExpressionAttributeNames == nil {
			i.ExpressionAttributeNames = map[string]string{}
		}
		if i.ExpressionAttributeValues == nil {
			i.ExpressionAttributeValues = Item{}
		}
	}

	// Key condition (Query)
	lcKey := LegacyCond{
		Expected: i.KeyConditions,
		Prefix:   "lk",  // don't clobber filter
		CondOp:   "AND", // must be for key expr
		Names:    i.ExpressionAttributeNames,
		Values:   i.ExpressionAttributeValues,
	}
	i.KeyCond, err = NewKeyCondition(i.KeyConditionExpression, idx, &lcKey, i)
	if err != nil {
		return nil, &merr.ErrExpr{Type: expr.KEY, Expr: i.KeyConditionExpression, Err: err}
	}
	if i.KeyCond != nil && i.KeyCond.Legacy {
		m = append(m, metrics.LegacyExprKey)
		i.KeyConditionExpression = lcKey.ConditionExpression
		i.KeyConditions = nil
	}

	// Filter
	lcFilter := LegacyCond{
		Prefix: "lf", // don't clobber key cond
		CondOp: i.ConditionalOperator,
		Names:  i.ExpressionAttributeNames,
		Values: i.ExpressionAttributeValues,
	}
	if i.Scan {
		lcFilter.Expected = i.ScanFilter
	} else {
		lcFilter.Expected = i.QueryFilter
	}
	i.Filter, err = NewFilter(i.FilterExpression, &lcFilter, i)
	if err != nil {
		return nil, &merr.ErrExpr{Type: expr.FILTER, Expr: i.FilterExpression, Err: err}
	}
	if i.Filter != nil && i.Filter.Legacy {
		m = append(m, metrics.LegacyExprFilter)
		i.FilterExpression = lcFilter.ConditionExpression
		i.QueryFilter = nil
		i.ScanFilter = nil
		i.ConditionalOperator = ""
	}

	// DDB doesn't allow empty maps for names or values
	if len(i.ExpressionAttributeNames) == 0 {
		i.ExpressionAttributeNames = nil
	}
	if len(i.ExpressionAttributeValues) == 0 {
		i.ExpressionAttributeValues = nil
	}

	// ----------------------------------------------------------------------
	// Select, IndexName, and Projection

	// "You cannot use both Select and ProjectionExpression ... unless the
	// value for Select is SPECIFIC_ATTRIBUTES."
	// https://docs.aws.amazon.com/amazondynamodb/latest/APIReference/API_Scan.html#DDB-Scan-request-Select
	if i.Projection != nil {
		if i.Select == "" {
			i.Select = SELECT_SPECIFIC_ATTRIBUTES
		} else if i.Select != SELECT_SPECIFIC_ATTRIBUTES {
			return nil, merr.BadRequest(merr.B_INVALID_SELECT, i.TableName, "Select must be SPECIFIC_ATTRIBUTES (or not set) with a projection")
		}
		// Note: mlrd doesn't impose this DDB limitation:
		//
		// "If you query or scan a global secondary index, you can only
		// request attributes that are projected into the index.
		// Global secondary index queries cannot fetch attributes from
		// the parent table."
		//
		// So whatever ProjectionExpression specifies will be fetched.
	} else {
		// -- No projection -------------------------------------------------

		// "If neither Select nor ProjectionExpression are specified [DDB] defaults
		// to ALL_ATTRIBUTES when accessing a table, and ALL_PROJECTED_ATTRIBUTES
		// when accessing an index."
		if i.Select == "" {
			if i.IndexName == "" { // primary key = table
				i.Select = SELECT_ALL_ATTRIBUTES
			} else {
				i.Select = SELECT_PROJECTED_ATTRIBUTES
			}
		}

		switch i.Select {
		case SELECT_ALL_ATTRIBUTES, SELECT_COUNT:
			// valid with or without index
		case SELECT_PROJECTED_ATTRIBUTES:
			// "Allowed only when querying an index."
			if i.IndexName == "" {
				return nil, merr.BadRequest(merr.B_INVALID_SELECT, i.TableName, "Select ALL_PROJECTED_ATTRIBUTES requires an IndexName")
			}
		case SELECT_SPECIFIC_ATTRIBUTES:
			return nil, merr.BadRequest(merr.B_INVALID_SELECT, i.TableName, "Select SPECIFIC_ATTRIBUTES requires a projection")
		default:
			return nil, merr.BadRequest(merr.B_INVALID_SELECT, i.TableName, fmt.Sprintf("invalid Select value: %s", i.Select))
		}
	}

	return m, nil
}

// Name implements the NameValue interface.
func (i *Select) Name(t expr.Token) string {
	return RealName(t, i.ExpressionAttributeNames)
}

// Value implements the NamveValue interface.
func (i *Select) Value(t expr.Token) Value {
	return RealValue(t, i.ExpressionAttributeValues)
}

func (i *Select) P() (**string, **Projection, **DeferredProjection, *map[string]string) {
	return &i.ProjectionExpression,
		&i.Projection,
		&i.DeferredProjection,
		&i.ExpressionAttributeNames
}

func (i *Select) Aliases() map[string]string {
	return i.ExpressionAttributeNames
}

func (i *Select) QueryInput() *dynamodb.QueryInput {
	return &dynamodb.QueryInput{
		TableName:                 &i.TableName,
		IndexName:                 nilstr(&i.IndexName),
		ExclusiveStartKey:         i.ExclusiveStartKey.AV(),
		ExpressionAttributeNames:  i.ExpressionAttributeNames,
		ExpressionAttributeValues: i.ExpressionAttributeValues.AV(),
		FilterExpression:          nilstr(&i.FilterExpression),
		KeyConditionExpression:    nilstr(&i.KeyConditionExpression),
		ProjectionExpression:      i.ProjectionExpression,
		ScanIndexForward:          i.ScanIndexForward,
		Limit:                     asInt32(i.Limit),
		ConsistentRead:            i.ConsistentRead,
		Select:                    SelectValues(i.Select),
	}
}

func (i *Select) ScanInput() *dynamodb.ScanInput {
	return &dynamodb.ScanInput{
		TableName:                 &i.TableName,
		IndexName:                 nilstr(&i.IndexName),
		ExclusiveStartKey:         i.ExclusiveStartKey.AV(),
		ExpressionAttributeNames:  i.ExpressionAttributeNames,
		ExpressionAttributeValues: i.ExpressionAttributeValues.AV(),
		FilterExpression:          nilstr(&i.FilterExpression),
		ProjectionExpression:      i.ProjectionExpression,
		Select:                    SelectValues(i.Select),
		Limit:                     asInt32(i.Limit),
		ConsistentRead:            i.ConsistentRead,
		Segment:                   i.Segment,
		TotalSegments:             i.TotalSegments,
	}
}

type SelectOutput struct {
	LastEvaluatedKey Item                    `json:",omitempty"`
	ConsumedCapacity *types.ConsumedCapacity `json:",omitempty"`
	Items            []Item
	Count            int
	ScannedCount     int
}

// --------------------------------------------------------------------------

type DeferredProjection struct {
	P *Projection
	A map[string]string
}

// An error occurred (ValidationException) when calling the Query
// operation: Either the KeyConditions or KeyConditionExpression parameter
// must be specified in the request.
//
// An error occurred (ValidationException) when calling the Query
// operation: Can not use both expression and non-expression parameters
// in the same request: Non-expression parameters: {KeyConditions}
// Expression parameters: {KeyConditionExpression}
