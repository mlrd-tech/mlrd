// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package ddb

import (
	"encoding/json"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

type TableInfo struct {
	Attributes map[string]string // name => type
	PrimaryKey *Index
	Indexes    map[string]*Index
	TableName  string
	ItemCount  int64
	Size       int64
}

func (t TableInfo) MarshalJSON() ([]byte, error) {
	d := &types.TableDescription{
		TableName:      aws.String(t.TableName),
		ItemCount:      aws.Int64(t.ItemCount),
		TableSizeBytes: aws.Int64(t.Size),
		KeySchema:      keySchema(t.PrimaryKey),
		// --
		TableStatus:               types.TableStatusActive,
		DeletionProtectionEnabled: aws.Bool(false),
	}

	gsi := make([]types.GlobalSecondaryIndexDescription, 0, len(t.Indexes))
	for name, idx := range t.Indexes {
		i := types.GlobalSecondaryIndexDescription{
			IndexName:   aws.String(name),
			KeySchema:   keySchema(idx),
			IndexStatus: types.IndexStatusActive,
		}
		if len(idx.Include) > 0 {
			i.Projection = &types.Projection{
				NonKeyAttributes: idx.Include,
				ProjectionType:   types.ProjectionTypeAll,
			}
		}
		gsi = append(gsi, i)
	}
	d.GlobalSecondaryIndexes = gsi

	type out struct {
		Table *types.TableDescription
	}
	return json.Marshal(out{d})
}

func keySchema(idx *Index) []types.KeySchemaElement {
	keys := []types.KeySchemaElement{
		{
			AttributeName: aws.String(idx.PkName),
			KeyType:       types.KeyType("HASH"),
		},
	}
	if idx.SortKey != "" {
		k := types.KeySchemaElement{
			AttributeName: aws.String(idx.SkName),
			KeyType:       types.KeyType("RANGE"),
		}
		keys = append(keys, k)
	}
	return keys
}
