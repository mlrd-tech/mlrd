// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"runtime/debug"
	"sync/atomic"
	"time"

	"github.com/mlrd-tech/mlrd/config"
	"github.com/mlrd-tech/mlrd/db"
	"github.com/mlrd-tech/mlrd/ddb"
	merr "github.com/mlrd-tech/mlrd/errors"
	"github.com/mlrd-tech/mlrd/limit"
	"github.com/mlrd-tech/mlrd/metrics"
	"github.com/mlrd-tech/mlrd/mlog"
)

func (a *API) batchWriteItem(rc requestContext) {
	// See writeItem for detailed comments; same logic applies here per-table.

	// -- Prepare -----------------------------------------------------------

	// Limit: sys.limit.batch-write-size
	maxSize := a.sys.Limit.Int(limit.BatchWriteSize)
	if len(rc.b) > maxSize {
		a.replyError(rc, merr.BadRequest(merr.B_INVALID, "", fmt.Sprintf("batch write too large: %d bytes > max %d bytes", len(rc.b), maxSize)))
		return
	}

	input := new(ddb.BatchWriteItemInput)
	if err := json.Unmarshal(rc.b, input); err != nil {
		if e, ok := err.(merr.Error); ok {
			a.replyError(rc, e)
		} else {
			a.replyError(rc, merr.ErrDecodeInput{As: "BatchWriteItemInput", Err: err})
		}
		return
	}

	// Before full validation, make sure there aren't too many batch writes.
	// Limit: sys.limit.batch-write-items
	cnt := 0
	maxWrites := a.sys.Limit.Int(limit.BatchWriteItems)
	for _, writes := range input.RequestItems {
		cnt += len(writes)
		if cnt > maxWrites {
			a.replyError(rc, merr.BadRequest(merr.B_INVALID, "", fmt.Sprintf("too many batch write items: %d > max %d", cnt, maxWrites)))
			return
		}
	}
	if cnt == 0 {
		a.replyError(rc, merr.BadRequest(merr.B_INVALID, "", "zero batch write items"))
		return
	}

	input.Rec = rc.rec // record SQL exec time

	var t0 time.Time
	if rc.rec {
		t0 = time.Now()
		defer func() { a.sysMetrics.Record(metrics.TReqBatchWrite, time.Since(t0).Microseconds()) }()
	}

	ddbWrites := map[string][]ddb.BatchWrite{}
	sqlWrites := map[string][]ddb.BatchWrite{} // SQL-only and dual write
	sqlOnly := map[string]bool{}
	redo := ddb.Writes{}
	notThrottled := len(input.RequestItems)
	notReadOnly := len(input.RequestItems)

	for tableName, writes := range input.RequestItems {
		rc2 := requestContext{w: rc.w} // per table
		tbl := a.getTable(&rc2, tableName, true, metrics.ReqWriteBatch)
		if tbl == nil {
			return
		}

		if !tbl.wcu() {
			notThrottled -= 1
			redo[tableName] = input.RequestItems[tableName]
			continue
		}

		var t0 time.Time
		if rc2.rec {
			input.Rec = true
			t0 = time.Now()
			defer func() { tbl.tm.Record(metrics.TReqTableWrite, time.Since(t0).Microseconds()) }()
		}

		mode := tbl.mode
		if tbl.mg != nil {
			var ok bool
			mode, ok = tbl.mg.WriteEnter()
			if !ok {
				notReadOnly -= 1
				redo[tableName] = input.RequestItems[tableName]
				continue
			}
			defer tbl.mg.WriteReturn()
		}

		// -- Validate ------------------------------------------------------

		if len(writes) == 0 {
			a.replyError(rc, merr.BadRequest(merr.B_INVALID, "", fmt.Sprintf("zero batch write items for table %s", tableName)))
			return
		}

		seen := map[[2]string]bool{}
		for i := range writes {
			// Write must be Put or Delete, not both
			if writes[i].Put == nil && writes[i].Delete == nil {
				a.replyError(rc, merr.BadRequest(
					merr.B_INVALID,
					tableName,
					fmt.Sprintf("write item %d: Put and Delete are nil; one must be set", i),
				))
				return
			}
			if writes[i].Put != nil && writes[i].Delete != nil {
				a.replyError(rc, merr.BadRequest(
					merr.B_INVALID,
					tableName,
					fmt.Sprintf("write item %d: Put and Delete are both set; only one must be set", i),
				))
				return
			}

			var key ddb.Item
			if writes[i].Put != nil {
				key = writes[i].Put.Item
			} else {
				key = writes[i].Delete.Key
				// See op == ddb.W_DEL in writeItem
				writes[i].Delete.SoftDelete = mode == config.MODE_1_BACKFILL || (mode >= config.MODE_4_SQL && tbl.keepDelete)
			}

			// Key value types (S, N, B) must be as defined in table key schema
			if err := key.Validate(tbl.DDB.KeyCodes); err != nil {
				a.replyError(rc, merr.BadRequest(merr.B_INVALID, tbl.tableName, err.Error()))
				return
			}

			// Key must have the primary key values
			if !tbl.DDB.PrimaryKey.HasValues(key) {
				a.replyError(rc, merr.BadRequest(
					merr.B_MISSING_KEY,
					tableName,
					"primary key",
				))
				return
			}

			// Key must be unique per table, can't Put and Delete same item
			flatKey := [2]string{}
			for k, v := range tbl.DDB.PrimaryKeyValues(key) {
				flatKey[k] = fmt.Sprintf("%v", v)
			}
			if seen[flatKey] {
				a.replyError(rc, merr.BadRequest(merr.B_INVALID, tbl.tableName, fmt.Sprintf("duplicate item: %v", tbl.DDB.PrimaryKeyValues(key))))
				return
			}
			seen[flatKey] = true
		}

		switch mode {
		case config.MODE_5_SQL, config.MODE_4_SQL: // write only SQL
			sqlWrites[tableName] = writes
			sqlOnly[tableName] = true
		case config.MODE_1_BACKFILL, config.MODE_0_DDB: // write only DDB
			ddbWrites[tableName] = writes
		default: // migration dual write
			sqlWrites[tableName] = writes
		}
	}

	if notThrottled == 0 { // all throttled
		a.replyError(rc, merr.ErrThrottled{})
		return
	}

	if notReadOnly == 0 { // all read-only
		a.replyError(rc, merr.ErrReadOnly{})
		return
	}

	// -- Execute -----------------------------------------------------------

	// Must execute DDB-only batch write first because if it returns an error
	// that cannot be mixed with successful or failed SQL-only or dual writes.
	if len(ddbWrites) > 0 {
		// Use DDB client for any table and track writes per table
		var anyTableName string
		nWrites := map[string][2]int{}
		for tableName, writes := range ddbWrites {
			if anyTableName == "" {
				anyTableName = tableName
			}
			nWrites[tableName] = [2]int{len(writes), 0} // [total, redo]
		}

		a.RLock()
		ddbClient := a.tables[anyTableName].tbl.ddbClient
		a.RUnlock()
		out, err := ddbClient.BatchWriteItem(rc.ctx, &ddb.BatchWriteItemInput{RequestItems: ddbWrites})
		if err != nil {
			a.replyError(rc, err)
			return
		}
		if len(out.UnprocessedItems) > 0 {
			maps.Copy(redo, out.UnprocessedItems)
			for tableName, notWritten := range out.UnprocessedItems {
				n := nWrites[tableName]
				n[1] = len(notWritten)
				nWrites[tableName] = n
			}
		}
		for tableName := range ddbWrites {
			a.RLock()
			tbl := a.tables[tableName].tbl
			a.RUnlock()
			n := nWrites[tableName]
			tbl.tm.IncN(metrics.ItemsWritten, n[0]-n[1]) // total - redo = written
		}
	}

	if len(sqlWrites) > 0 {
		a.pwrite(rc.ctx, sqlWrites, sqlOnly, redo)
	}

	out := &ddb.BatchWriteItemOutput{
		UnprocessedItems: redo,
	}
	a.reply(rc, out)
}

func (a *API) pwrite(ctx context.Context, writes map[string][]ddb.BatchWrite, sqlOnly map[string]bool, redo ddb.Writes) {
	// Use semaphore to execute SQL and dual writes in limited parallel
	p := db.NewParallel(a.sys.Limit.Int(limit.BatchWriteParallel))
	timeout := &atomic.Bool{}
	for tableName, writes := range writes {
		// Redo all remaining tables on timeout
		if timeout.Load() {
			redo[tableName] = writes
			continue
		}

		a.RLock()
		tbl := a.tables[tableName].tbl
		a.RUnlock()

		// SQL-only writes can use WriteMany to possibly bulk write. This SQL
		// store method respects p Parallel, too.
		if sqlOnly[tableName] {
			failed, err := tbl.sqlStore.WriteMany(ctx, writes, p)
			if err != nil {
				redo[tableName] = writes
				mlog.Warn(mlog.TABLE, tableName, "batch write error: %v; redo all %d writes", err, len(writes))
			} else if len(failed) > 0 {
				redo[tableName] = failed
				tbl.tm.IncN(metrics.ItemsWritten, len(writes)-len(failed))
			} else {
				tbl.tm.IncN(metrics.ItemsWritten, len(writes))
			}
			continue
		}

		// Dual write doesn't support batches, so convert each to WriteItem
		// and write separately (but still in parallel).
		var failed db.Slice[ddb.BatchWrite] // thread-safe []ddb.BatchWrite
		for i := range writes {
			p.Next()
			if timeout.Load() {
				p.Done()
				failed.Append(writes[i:]...)
				break
			}
			input := ddb.WriteItem{TableName: tableName}
			if writes[i].Put != nil {
				input.Item = writes[i].Put.Item
			} else {
				input.Key = writes[i].Delete.Key
			}
			go func() {
				defer func() {
					if err := recover(); err != nil {
						tbl.tm.Inc(metrics.Panic)
						mlog.Warn(mlog.TABLE, tableName, "PANIC: batch write error: %v: %s", err, debug.Stack())
						failed.Append(writes[i])
					}
					p.Done()
				}()
				if _, err := tbl.mg.TxW(ctx, &input); err != nil {
					timeout.Store(ctx.Err() != nil)
					failed.Append(writes[i])
					mlog.Warn(mlog.TABLE, tableName, "batch write error: %v", err)
				}
			}()
		}
		p.Wait()
		f := failed.Slice()
		if len(f) > 0 {
			redo[tableName] = f
		}
		tbl.tm.IncN(metrics.ItemsWritten, len(writes)-len(f))
	}
}
