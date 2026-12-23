// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package ddb

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	maws "github.com/mlrd-tech/mlrd/aws"
	merr "github.com/mlrd-tech/mlrd/errors"
	"github.com/mlrd-tech/mlrd/metrics"
	"github.com/mlrd-tech/mlrd/mlog"
)

func NewCtrlClient(ctx context.Context, acct maws.Account) (*dynamodb.Client, string, error) {
	awscfg, err := acct.Config(ctx)
	if err != nil {
		return nil, "", err
	}
	c := dynamodb.NewFromConfig(awscfg)

	endpoint, err := c.Options().EndpointResolverV2.ResolveEndpoint(ctx, dynamodb.EndpointParameters{
		Region:   &awscfg.Region,
		Endpoint: c.Options().BaseEndpoint, // custom endpoint, if any
	})
	if err != nil {
		return nil, "", err
	}
	url := endpoint.URI.String()
	mlog.Info(mlog.INIT, "", "control plane DDB endpoint: %s", url)
	return c, url, nil
}

// recHTTP records the last HTTP response from DynamoDB so it can be mirrored
// back to the client.
type recHTTP struct {
	h      *http.Client
	header http.Header
	body   []byte
	code   int
	all    bool // record body on success, too (default: only errors)
}

func (r *recHTTP) err(op string, err error) merr.ErrDDB {
	return merr.ErrDDB{
		Op:     op,
		Err:    err,
		Code:   r.code,
		Body:   r.body,
		Header: r.header,
	}
}

func (c *recHTTP) Do(r *http.Request) (*http.Response, error) {
	resp, err := c.h.Do(r)
	if err != nil {
		return nil, err
	}
	c.code = resp.StatusCode
	if c.code >= 400 || c.all {
		c.body, err = io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil && c.code < 400 {
			return nil, err // don't return a truncated body as success
		}
		resp.Body = io.NopCloser(bytes.NewReader(c.body)) // let DDB client re-read
		c.header = http.Header{}
		for k := range resp.Header {
			if !strings.HasPrefix(k, "X-Amzn") {
				continue
			}
			c.header.Set(k, resp.Header.Get(k))
		}
	}
	return resp, nil
}

type Client struct {
	tbl *Table
	tm  *metrics.Recorder
	c   *dynamodb.Client
	h   *http.Client
	URL string
}

func NewClient(tbl *Table, tm *metrics.Recorder) *Client {
	return &Client{
		tbl: tbl,
		tm:  tm,
		h:   &http.Client{},
	}
}

func (c *Client) DDB() *dynamodb.Client {
	return c.c
}

func (c *Client) Init(ctx context.Context, acct maws.Account, autoTable bool) error {
	mlog.Debug(mlog.INIT, c.tbl.TableName, "ddb.Client.Init: %+v", acct)
	awscfg, err := acct.Config(ctx)
	if err != nil {
		return err
	}
	mlog.Info(mlog.INIT, c.tbl.TableName, "region: %s", awscfg.Region)

	// Create client and DescribeTable to verify the AWS config
	c.c = dynamodb.NewFromConfig(awscfg)

	// Set DDB URL to proxy reqeusts
	endpoint, err := c.c.Options().EndpointResolverV2.ResolveEndpoint(ctx, dynamodb.EndpointParameters{
		Region:   &awscfg.Region,
		Endpoint: c.c.Options().BaseEndpoint, // custom endpoint, if any
	})
	if err != nil {
		return err
	}
	c.URL = endpoint.URI.String()

	input := &dynamodb.DescribeTableInput{
		TableName: &c.tbl.TableName,
	}
	out, err := c.c.DescribeTable(ctx, input)
	if err != nil {
		if _, ok := errors.AsType[*types.ResourceNotFoundException](err); ok {
			return fmt.Errorf("table does not exist")
		}
		return err
	}

	if !autoTable {
		mlog.Debug(mlog.INIT, c.tbl.TableName, "auto-table disabled")
		return nil
	}

	pri := c.tbl.PrimaryKey
	if pri == nil {
		c.tbl.PrimaryKey = &Index{}
		pri = c.tbl.PrimaryKey
	}

	def := map[string]string{}
	for _, a := range out.Table.AttributeDefinitions {
		def[*a.AttributeName] = string(a.AttributeType)
	}
	for _, k := range out.Table.KeySchema {
		keyType := def[*k.AttributeName]
		switch k.KeyType {
		case "HASH":
			pri.PartitionKey = keyType + "," + *k.AttributeName
		case "RANGE":
			pri.SortKey = keyType + "," + *k.AttributeName
		}
	}
	if err := pri.Parse("", nil); err != nil {
		return err
	}

	if c.tbl.Indexes == nil {
		c.tbl.Indexes = map[string]*Index{}
	}
	for _, gsi := range out.Table.GlobalSecondaryIndexes {
		if string(gsi.IndexStatus) != "ACTIVE" {
			mlog.Warn(mlog.DDB, "skipping GSI %s because status is %s", *gsi.IndexName, string(gsi.IndexStatus))
			continue
		}
		idx := &Index{}
		for _, k := range gsi.KeySchema {
			keyType := def[*k.AttributeName]
			switch k.KeyType {
			case "HASH":
				idx.PartitionKey = keyType + "," + *k.AttributeName
			case "RANGE":
				idx.SortKey = keyType + "," + *k.AttributeName
			}
		}
		if err := idx.Parse(*gsi.IndexName, pri); err != nil {
			return err
		}
		c.tbl.Indexes[*gsi.IndexName] = idx
	}

	idxNames := strings.Join(slices.Sorted(maps.Keys(c.tbl.Indexes)), ", ")
	i := "indexes"
	if len(c.tbl.Indexes) == 1 {
		i = "index"
	}
	mlog.Info(mlog.INIT, c.tbl.TableName, "auto-table: %s/%s, %d %s: %s", pri.PartitionKey, pri.SortKey, len(c.tbl.Indexes), i, idxNames)

	return nil
}

func (c *Client) GetItem(ctx context.Context, input *GetItemInput) (*GetItemOutput, merr.Error) {
	var t0 time.Time
	if input.Rec {
		t0 = time.Now()
		defer func() {
			c.tm.Record(metrics.TDDBRead, time.Since(t0).Microseconds())
		}()
	}
	c.tm.Inc(metrics.DDBGetItem)
	rec := recHTTP{h: c.h}
	setClient := func(o *dynamodb.Options) { o.HTTPClient = &rec }
	output, err := c.c.GetItem(ctx, input.DDB(), setClient)
	if err != nil {
		return nil, rec.err("GetItem", err)
	}
	return &GetItemOutput{
		GetItemOutput: output,
		Item:          NewItem(output.Item),
	}, nil
}

func (c *Client) PutItem(ctx context.Context, input *WriteItem) (*WriteItemOutput, merr.Error) {
	var t0 time.Time
	if input.Rec {
		t0 = time.Now()
		defer func() {
			c.tm.Record(metrics.TDDBWrite, time.Since(t0).Microseconds())
		}()
	}
	c.tm.Inc(metrics.DDBPutItem)
	rec := recHTTP{h: c.h}
	setClient := func(o *dynamodb.Options) { o.HTTPClient = &rec }
	output, err := c.c.PutItem(ctx, input.PutItemInput(), setClient)
	if err != nil {
		return nil, rec.err("PutItem", err)
	}
	return &WriteItemOutput{
		PutItemOutput: output,
		Attributes:    NewItem(output.Attributes),
	}, nil
}

func (c *Client) DeleteItem(ctx context.Context, input *WriteItem) (*WriteItemOutput, merr.Error) {
	var t0 time.Time
	if input.Rec {
		t0 = time.Now()
		defer func() {
			c.tm.Record(metrics.TDDBWrite, time.Since(t0).Microseconds())
		}()
	}
	c.tm.Inc(metrics.DDBDeleteItem)
	rec := recHTTP{h: c.h}
	setClient := func(o *dynamodb.Options) { o.HTTPClient = &rec }
	output, err := c.c.DeleteItem(ctx, input.DeleteItemInput(), setClient)
	if err != nil {
		return nil, rec.err("DeleteItem", err)
	}
	return &WriteItemOutput{
		DeleteItemOutput: output,
		Attributes:       NewItem(output.Attributes),
	}, nil
}

func (c *Client) UpdateItem(ctx context.Context, input *WriteItem) (*WriteItemOutput, merr.Error) {
	var t0 time.Time
	if input.Rec {
		t0 = time.Now()
		defer func() {
			c.tm.Record(metrics.TDDBWrite, time.Since(t0).Microseconds())
		}()
	}
	c.tm.Inc(metrics.DDBUpdateItem)
	rec := recHTTP{h: c.h}
	setClient := func(o *dynamodb.Options) { o.HTTPClient = &rec }
	output, err := c.c.UpdateItem(ctx, input.UpdateItemInput(), setClient)
	if err != nil {
		return nil, rec.err("UpdateItem", err)
	}
	return &WriteItemOutput{
		UpdateItemOutput: output,
		Attributes:       NewItem(output.Attributes),
	}, nil
}

// --------------------------------------------------------------------------
// Scan and Query
// --------------------------------------------------------------------------

func (c *Client) Query(ctx context.Context, input *Select) (*SelectOutput, merr.Error) {
	var t0 time.Time
	if input.Rec {
		t0 = time.Now()
		defer func() {
			c.tm.Record(metrics.TDDBRead, time.Since(t0).Microseconds())
		}()
	}
	c.tm.Inc(metrics.DDBQuery)
	rec := recHTTP{h: c.h}
	setClient := func(o *dynamodb.Options) { o.HTTPClient = &rec }
	output, err := c.c.Query(ctx, input.QueryInput(), setClient)
	if err != nil {
		return nil, rec.err("Query", err)
	}
	res := &SelectOutput{
		Items:            make([]Item, len(output.Items)),
		LastEvaluatedKey: NewItem(output.LastEvaluatedKey),
		Count:            int(output.Count),
		ScannedCount:     int(output.ScannedCount),
		ConsumedCapacity: output.ConsumedCapacity,
	}
	for i := range res.Items {
		res.Items[i] = NewItem(output.Items[i])
	}
	return res, nil
}

func (c *Client) Scan(ctx context.Context, input *Select) (*SelectOutput, merr.Error) {
	var t0 time.Time
	if input.Rec {
		t0 = time.Now()
		defer func() {
			c.tm.Record(metrics.TDDBRead, time.Since(t0).Microseconds())
		}()
	}
	c.tm.Inc(metrics.DDBScan)
	rec := recHTTP{h: c.h}
	setClient := func(o *dynamodb.Options) { o.HTTPClient = &rec }
	output, err := c.c.Scan(ctx, input.ScanInput(), setClient)
	if err != nil {
		return nil, rec.err("Scan", err)
	}
	res := &SelectOutput{
		Items:            make([]Item, len(output.Items)),
		LastEvaluatedKey: NewItem(output.LastEvaluatedKey),
		Count:            int(output.Count),
		ScannedCount:     int(output.ScannedCount),
		ConsumedCapacity: output.ConsumedCapacity,
	}
	for i := range res.Items {
		res.Items[i] = NewItem(output.Items[i])
	}
	return res, nil
}

// --------------------------------------------------------------------------
// Batch operations
// --------------------------------------------------------------------------

func (c *Client) BatchGetItem(ctx context.Context, input *BatchGetItemInput) (*BatchGetItemOutput, merr.Error) {
	var t0 time.Time
	if input.Rec {
		t0 = time.Now()
		defer func() {
			c.tm.Record(metrics.TDDBRead, time.Since(t0).Microseconds())
		}()
	}
	c.tm.Inc(metrics.DDBBatchGetItem)
	rec := recHTTP{h: c.h}
	setClient := func(o *dynamodb.Options) { o.HTTPClient = &rec }
	res, err := c.c.BatchGetItem(ctx, input.DDB(), setClient)
	if err != nil {
		return nil, rec.err("BatchGetItem", err)
	}
	return NewBatchGetItemOutput(res), nil
}

func (c *Client) BatchWriteItem(ctx context.Context, input *BatchWriteItemInput) (*BatchWriteItemOutput, merr.Error) {
	var t0 time.Time
	if input.Rec {
		t0 = time.Now()
		defer func() {
			c.tm.Record(metrics.TDDBWrite, time.Since(t0).Microseconds())
		}()
	}
	c.tm.Inc(metrics.DDBBatchWriteItem)
	rec := recHTTP{h: c.h}
	setClient := func(o *dynamodb.Options) { o.HTTPClient = &rec }
	res, err := c.c.BatchWriteItem(ctx, input.DDB(), setClient)
	if err != nil {
		return nil, rec.err("BatchWriteItem", err)
	}
	return NewBatchWriteItemOutput(res), nil
}

// --------------------------------------------------------------------------

// DescribeTable returns the raw JSON response from DDB so it can be sent to
// the client unchanged. Don't return and re-encode the SDK output struct:
// encoding/json writes its timestamps as RFC 3339 strings, but DDB clients
// require Unix timestamps (numbers).
func (c *Client) DescribeTable(ctx context.Context, tableName string) (json.RawMessage, merr.Error) { // @AI [dn]
	rec := recHTTP{h: c.h, all: true}
	setClient := func(o *dynamodb.Options) { o.HTTPClient = &rec }
	_, err := c.c.DescribeTable(ctx, &dynamodb.DescribeTableInput{TableName: aws.String(tableName)}, setClient)
	if err != nil {
		return nil, rec.err("DescribeTable", err)
	}
	return rec.body, nil
}
