// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package test

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/mlrd-tech/mlrd/config"
	"github.com/mlrd-tech/mlrd/ddb"
	"github.com/mlrd-tech/mlrd/migration"
)

type httpClient struct {
	c *http.Client
}

func (c *httpClient) Do(r *http.Request) (*http.Response, error) {
	res, err := c.c.Do(r)
	return res, err
}

var HC dynamodb.HTTPClient = &httpClient{c: &http.Client{}}

func Client(endpoint string) *dynamodb.Client {
	opts := dynamodb.Options{
		Credentials:                     credentials.NewStaticCredentialsProvider("local", "local", "local"),
		Region:                          "local",
		DisableValidateResponseChecksum: true,
		BaseEndpoint:                    aws.String(endpoint),
		Retryer:                         aws.NopRetryer{},
		// HTTPClient: HC,
	}
	return dynamodb.New(opts)
}

func TableDef(testTable string, tc *config.Table, mode byte, m *migration.Config) (*dynamodb.CreateTableInput, error) {
	ddbTable := tc.DDB
	keys := []types.KeySchemaElement{}
	keydefs := []types.AttributeDefinition{}
	addIndex(ddbTable.PrimaryKey, &keys, &keydefs)
	var gsi []types.GlobalSecondaryIndex
	if len(ddbTable.Indexes) > 0 {
		gsi = make([]types.GlobalSecondaryIndex, 0, len(ddbTable.Indexes))
		for name, idx := range ddbTable.Indexes {
			if name[0] == '$' {
				continue
			}

			keys := []types.KeySchemaElement{}
			addIndex(idx, &keys, &keydefs)

			p := &types.Projection{}
			if idx.Project == "" {
				p.ProjectionType = types.ProjectionTypeAll
			} else {
				// DDB ProjectionType is case-sensitive
				p.ProjectionType = types.ProjectionType(strings.ToUpper(idx.Project))
			}
			if len(idx.Include) != 0 {
				p.NonKeyAttributes = idx.Include
			}
			i := types.GlobalSecondaryIndex{
				IndexName:  &name,
				KeySchema:  keys,
				Projection: p,
				ProvisionedThroughput: &types.ProvisionedThroughput{
					ReadCapacityUnits:  aws.Int64(5),
					WriteCapacityUnits: aws.Int64(5),
				},
			}
			gsi = append(gsi, i)
		}
	}
	if len(gsi) == 0 {
		gsi = nil
	}

	input := &dynamodb.CreateTableInput{
		TableName:            aws.String(testTable),
		KeySchema:            keys,
		AttributeDefinitions: keydefs,
		TableClass:           "STANDARD",
		BillingMode:          "PROVISIONED",
		ProvisionedThroughput: &types.ProvisionedThroughput{
			ReadCapacityUnits:  aws.Int64(5),
			WriteCapacityUnits: aws.Int64(5),
		},
		GlobalSecondaryIndexes: gsi,
		Tags: []types.Tag{
			{
				Key:   aws.String("mode"),
				Value: aws.String(config.ModeName[mode]),
			},
		},
	}

	tags := []types.Tag{}
	if len(tc.Flags) > 0 {
		tags = append(tags, types.Tag{
			Key:   aws.String("disable"),
			Value: aws.String(strings.Join(tc.Flags, ",")),
		})
	}
	if m != nil {
		bytes, err := json.Marshal(m)
		if err != nil {
			return nil, err
		}
		tags = append(tags, types.Tag{
			Key:   aws.String("migration"),
			Value: aws.String(string(bytes)),
		})
	}
	if len(tags) > 0 {
		input.Tags = tags
	}
	return input, nil
}

func newKeyDef(a string, keydefs *[]types.AttributeDefinition) bool {
	for _, def := range *keydefs {
		if *def.AttributeName == a {
			return false
		}
	}
	return true
}

func addIndex(idx *ddb.Index, keys *[]types.KeySchemaElement, keydefs *[]types.AttributeDefinition) {
	*keys = append(*keys, types.KeySchemaElement{
		AttributeName: aws.String(idx.PkName),
		KeyType:       types.KeyType("HASH"),
	})
	if newKeyDef(idx.PkName, keydefs) {
		*keydefs = append(*keydefs, types.AttributeDefinition{
			AttributeName: aws.String(idx.PkName),
			AttributeType: types.ScalarAttributeType(idx.PkCode.String()),
		})
	}
	if idx.SortKey != "" {
		*keys = append(*keys, types.KeySchemaElement{
			AttributeName: aws.String(idx.SkName),
			KeyType:       types.KeyType("RANGE"),
		})
		if newKeyDef(idx.SkName, keydefs) {
			*keydefs = append(*keydefs, types.AttributeDefinition{
				AttributeName: aws.String(idx.SkName),
				AttributeType: types.ScalarAttributeType(idx.SkCode.String()),
			})
		}
	}
}
