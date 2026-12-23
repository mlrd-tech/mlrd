// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package test

import (
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/mlrd-tech/mlrd/ddb"
)

type OpOpt func(input any)

func WithProjection(p string) OpOpt {
	return func(input any) {
		switch t := input.(type) {
		case *dynamodb.GetItemInput:
			t.ProjectionExpression = aws.String(p)
		case *dynamodb.BatchGetItemInput:
			for tableName, b := range t.RequestItems {
				b.ProjectionExpression = aws.String(p)
				t.RequestItems[tableName] = b
			}
		case *dynamodb.QueryInput:
			t.ProjectionExpression = aws.String(p)
		case *dynamodb.ScanInput:
			t.ProjectionExpression = aws.String(p)
		}
	}
}

func WithNames(names map[string]string) OpOpt {
	return func(input any) {
		switch t := input.(type) {
		case *dynamodb.GetItemInput:
			t.ExpressionAttributeNames = names
		case *dynamodb.BatchGetItemInput:
			for tableName, b := range t.RequestItems {
				b.ExpressionAttributeNames = names
				t.RequestItems[tableName] = b
			}
		case *dynamodb.QueryInput:
			t.ExpressionAttributeNames = names
		case *dynamodb.ScanInput:
			t.ExpressionAttributeNames = names
		case *dynamodb.PutItemInput:
			t.ExpressionAttributeNames = names
		case *dynamodb.UpdateItemInput:
			t.ExpressionAttributeNames = names
		case *dynamodb.DeleteItemInput:
			t.ExpressionAttributeNames = names

		}
	}
}

func WithValues(values map[string]types.AttributeValue) OpOpt {
	return func(input any) {
		switch t := input.(type) {
		case *dynamodb.QueryInput:
			t.ExpressionAttributeValues = values
		case *dynamodb.ScanInput:
			t.ExpressionAttributeValues = values
		case *dynamodb.PutItemInput:
			t.ExpressionAttributeValues = values
		case *dynamodb.UpdateItemInput:
			t.ExpressionAttributeValues = values
		case *dynamodb.DeleteItemInput:
			t.ExpressionAttributeValues = values
		}
	}
}

func WithLimit(n int32) OpOpt {
	return func(input any) {
		switch t := input.(type) {
		case *dynamodb.QueryInput:
			t.Limit = aws.Int32(n)
		case *dynamodb.ScanInput:
			t.Limit = aws.Int32(n)
		}
	}
}

func WithReturnValues(rv ddb.ReturnValue, onCCF bool) OpOpt {
	v := ddb.ReturnValues(rv)
	return func(input any) {
		switch t := input.(type) {
		case *dynamodb.PutItemInput:
			t.ReturnValues = v
			if onCCF {
				t.ReturnValuesOnConditionCheckFailure = types.ReturnValuesOnConditionCheckFailureAllOld
			}
		case *dynamodb.UpdateItemInput:
			t.ReturnValues = v
			if onCCF {
				t.ReturnValuesOnConditionCheckFailure = types.ReturnValuesOnConditionCheckFailureAllOld
			}
		case *dynamodb.DeleteItemInput:
			t.ReturnValues = v
			if onCCF {
				t.ReturnValuesOnConditionCheckFailure = types.ReturnValuesOnConditionCheckFailureAllOld
			}
		}
	}
}

func WithSelect(s string) OpOpt {
	ds := types.Select(s)
	return func(input any) {
		switch t := input.(type) {
		case *dynamodb.QueryInput:
			t.Select = ds
		case *dynamodb.ScanInput:
			t.Select = ds
		}
	}
}

func WithCondition(cond string) OpOpt {
	return func(input any) {
		switch t := input.(type) {
		case *dynamodb.PutItemInput:
			t.ConditionExpression = aws.String(cond)
		case *dynamodb.UpdateItemInput:
			t.ConditionExpression = aws.String(cond)
		case *dynamodb.DeleteItemInput:
			t.ConditionExpression = aws.String(cond)
		}
	}
}

func WithFilter(f string) OpOpt {
	return func(input any) {
		switch t := input.(type) {
		case *dynamodb.QueryInput:
			t.FilterExpression = &f
		case *dynamodb.ScanInput:
			t.FilterExpression = &f
		default:
			panic("filter cond only for Scan and Query")
		}
	}
}

func WithIndex(name string) OpOpt {
	return func(input any) {
		switch t := input.(type) {
		case *dynamodb.QueryInput:
			t.IndexName = &name
		case *dynamodb.ScanInput:
			t.IndexName = &name
		default:
			panic("index name only for Scan and Query")
		}
	}
}

func WithStartKey(key ddb.Item) OpOpt {
	return func(input any) {
		var av map[string]types.AttributeValue
		if len(key) > 0 {
			av = key.AV()
		}
		switch t := input.(type) {
		case *dynamodb.QueryInput:
			t.ExclusiveStartKey = av
		case *dynamodb.ScanInput:
			t.ExclusiveStartKey = av
		default:
			panic("start key only for Scan and Query")
		}
	}
}

func WithForward(forward bool) OpOpt {
	return func(input any) {
		switch t := input.(type) {
		case *dynamodb.QueryInput:
			t.ScanIndexForward = aws.Bool(forward)
		default:
			panic("scan index forward only for Query")
		}
	}
}

func WithWrongKey(item ddb.Item) OpOpt {
	return func(input any) {
		switch t := input.(type) {
		case *dynamodb.UpdateItemInput:
		case *dynamodb.DeleteItemInput:
			t.Key = item.AV()
		}
	}
}

func WithRawItem(r map[string]types.AttributeValue) OpOpt {
	return func(input any) {
		switch t := input.(type) {
		case *dynamodb.UpdateItemInput:
		case *dynamodb.DeleteItemInput:
		case *dynamodb.GetItemInput:
			t.Key = r
		case *dynamodb.PutItemInput:
			t.Item = r
		}
	}
}
