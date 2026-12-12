// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/mlrd-tech/mlrd/config"
	"github.com/mlrd-tech/mlrd/ddb"
	merr "github.com/mlrd-tech/mlrd/errors"
	"github.com/mlrd-tech/mlrd/limit"
	"github.com/mlrd-tech/mlrd/metrics"
	"github.com/mlrd-tech/mlrd/migration"
	"github.com/mlrd-tech/mlrd/store"
)

func (a *API) batchGetItem(rc requestContext) {
	// See getItem for detailed comments; same logic applies here per-table.

	// -- Prepare  ----------------------------------------------------------

	// Limit: sys.limit.batch-get-size
	maxSize := a.sys.Limit.Int(limit.BatchGetSize)
	if len(rc.b) > maxSize {
		a.replyError(rc, merr.BadRequest(merr.B_INVALID, "", fmt.Sprintf("batch get too large: %d bytes > max %d bytes", len(rc.b), maxSize)))
		return
	}

	input := new(ddb.BatchGetItemInput)
	if err := json.Unmarshal(rc.b, input); err != nil {
		a.replyError(rc, merr.ErrDecodeInput{As: "BatchGetItemInput", Err: err})
		return
	}

	// Before full validation, make sure there aren't too many batch gets.
	// Limit: sys.limit.batch-get-items
	cnt := 0
	maxAllowed := a.sys.Limit.Int(limit.BatchGetItems)
	for tableName, b := range input.RequestItems {
		if b == nil || len(b.Keys) == 0 {
			a.replyError(rc, merr.BadRequest(merr.B_INVALID, "", fmt.Sprintf("zero batch get items for table %s", tableName)))
			return
		}
		cnt += len(b.Keys)
		if cnt > maxAllowed {
			a.replyError(rc, merr.BadRequest(merr.B_INVALID, "", fmt.Sprintf("too many batch get items: %d > max %d", cnt, maxAllowed)))
			return
		}
	}
	if cnt == 0 {
		a.replyError(rc, merr.BadRequest(merr.B_INVALID, "", "zero batch get items"))
		return
	}

	// Read each table according to its migration step, if any. An app might
	// read tables A and B together, and since tables are independent, one
	// could be in migration. For example, A is SQL-only but B is migrating
	// and still reading from DDB.
	readDDB := &ddb.BatchGetItemInput{
		// BatchGetItemInput: input.BatchGetItemInput,
		RequestItems: map[string]*ddb.BatchItems{},
	}
	readSQL := &ddb.BatchGetItemInput{
		// BatchGetItemInput: input.BatchGetItemInput,
		RequestItems: map[string]*ddb.BatchItems{},
	}

	res := &ddb.BatchGetItemOutput{
		Responses:       map[string][]ddb.Item{},
		UnprocessedKeys: map[string]*ddb.BatchItems{},
	}
	notThrottled := len(input.RequestItems)

	for tableName, b := range input.RequestItems {
		rc2 := requestContext{w: rc.w} // per table
		tbl := a.getTable(&rc2, tableName, false, metrics.ReqGetBatch)
		if tbl == nil {
			return
		}

		// See comment below on `if notThrottled == 0`
		if !tbl.rcu() {
			notThrottled -= 1
			res.UnprocessedKeys[tableName] = b
			delete(input.RequestItems, tableName)
			continue
		}

		var t0 time.Time
		if rc2.rec {
			b.Rec = true
			t0 = time.Now()
			defer func() { tbl.tm.Record(metrics.TReqTableRead, time.Since(t0).Microseconds()) }()
		}

		mode := tbl.mode
		if tbl.mg != nil {
			mode = tbl.mg.ReadEnter()
		}

		// -- Validate ------------------------------------------------------

		for _, key := range b.Keys {
			if err := key.Validate(tbl.DDB.KeyCodes); err != nil {
				a.replyError(rc, merr.BadRequest(merr.B_INVALID, tbl.tableName, err.Error()))
				return
			}
			if !tbl.DDB.PrimaryKey.HasValues(key) {
				a.replyError(rc, merr.BadRequest(merr.B_MISSING_KEY, tableName, "primary key"))
				return
			}
		}

		if legacy, err := b.ParseProjection(); err != nil {
			a.replyError(rc, err)
			return
		} else if legacy {
			tbl.tm.Inc(metrics.LegacyExprProjection)
		}

		b.Read2 = migration.READ2_NONE
		if tbl.mg != nil {
			b.Read2 = tbl.mg.Read2(mode, b)
		}

		if mode >= config.MODE_3_PRE_SQL {
			readSQL.RequestItems[tableName] = b
		} else {
			readDDB.RequestItems[tableName] = b
		}
	}

	// "If BatchWriteItem cannot process _any_ items due to throttling ... it
	// returns a [throttling error]" (emphasis mine). I think that statement
	// means "if _all_ tables are throttled, then return a throttling error"
	// because if any table can be read, then the rest (which were throttled)
	// are returned in UnprocessedKeys and the multi-table throttling errors
	// are essentially muted.
	if notThrottled == 0 { // all throttled
		a.replyError(rc, merr.ErrThrottled{})
		return
	}

	// -- Execute -----------------------------------------------------------

	if len(readSQL.RequestItems) > 0 {
		err := a.batchGetItemSQL(rc.ctx, readSQL, res)
		if err != nil {
			a.replyError(rc, err)
			return
		}
	}

	if len(readDDB.RequestItems) > 0 {
		err := a.batchGetItemDDB(rc.ctx, readDDB, res)
		if err != nil {
			a.replyError(rc, err)
			return
		}
	}

	a.reply(rc, res)
}

func (a *API) batchGetItemSQL(ctx context.Context, input *ddb.BatchGetItemInput, res *ddb.BatchGetItemOutput) merr.Error {
	// Use semaphore to execute SQL and dual writes in limited parallel
	p := store.NewParallel(a.sys.Limit.Int(limit.BatchGetParallel))

	for tableName, batchItems := range input.RequestItems {
		a.RLock()
		tbl := a.tables[tableName].tbl
		a.RUnlock()
		items, redo, err := tbl.sqlStore.GetMany(ctx, batchItems, p)
		if err != nil {
			res.UnprocessedKeys[tableName] = batchItems
			return err
		}
		if len(redo) > 0 {
			u := res.UnprocessedKeys[tableName]
			if u == nil {
				u = &ddb.BatchItems{
					ConsistentRead:           batchItems.ConsistentRead,
					ProjectionExpression:     batchItems.ProjectionExpression,
					ExpressionAttributeNames: batchItems.ExpressionAttributeNames,
				}
				res.UnprocessedKeys[tableName] = u
			}
			u.Keys = append(u.Keys, redo...)
		}
		if len(items) > 0 {
			tbl.tm.IncN(metrics.ItemsRead, len(items))
			res.Responses[tableName] = items
		}
	}
	return nil
}

func (a *API) batchGetItemDDB(ctx context.Context, input *ddb.BatchGetItemInput, res *ddb.BatchGetItemOutput) merr.Error {
	var anyTableName string
	for tableName := range input.RequestItems {
		if anyTableName == "" {
			anyTableName = tableName
		}
	}

	a.RLock()
	anyti := a.tables[anyTableName]
	a.RUnlock()
	ddbres, err := anyti.tbl.ddbClient.BatchGetItem(ctx, input)
	if err != nil {
		// The whole request failed, e.g. "BatchGetItem, https response error
		// StatusCode: 400, ValidationException: Too many items requested..."
		return err
	}
	if len(ddbres.UnprocessedKeys) > 0 {
		for tableName, b := range ddbres.UnprocessedKeys {
			u := res.UnprocessedKeys[tableName]
			if u == nil {
				u = &ddb.BatchItems{
					ConsistentRead:           b.ConsistentRead,
					ProjectionExpression:     b.ProjectionExpression,
					ExpressionAttributeNames: b.ExpressionAttributeNames,
				}
				res.UnprocessedKeys[tableName] = u
			}
			u.Keys = append(u.Keys, b.Keys...)
		}
	}

	for tableName, items := range ddbres.Responses {
		if len(items) == 0 {
			continue
		}
		a.RLock()
		ti := a.tables[tableName]
		a.RUnlock()
		ti.tbl.tm.IncN(metrics.ItemsRead, len(items))
		b := input.RequestItems[tableName]
		if b.Read2 != migration.READ2_NONE {
			switch b.Read2 {
			case migration.READ2_READFILL:
				for _, item := range items {
					ti.tbl.mg.Readfill(ctx, item)
				}
			case migration.READ2_SHADOW_READ:
				for i := range items {
					ti.tbl.mg.ShadowRead(ctx, items[i])
				}
			}
		}

		res.Responses[tableName] = items
	}
	return nil
}
