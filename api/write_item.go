// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/mlrd-tech/mlrd/config"
	"github.com/mlrd-tech/mlrd/ddb"
	merr "github.com/mlrd-tech/mlrd/errors"
	"github.com/mlrd-tech/mlrd/metrics"
	"github.com/mlrd-tech/mlrd/mlog"
)

func (a *API) writeItem(rc requestContext) {
	// -- Prepare -----------------------------------------------------------

	// 1. Decode raw bytes from client
	input := new(ddb.WriteItem)
	if err := json.Unmarshal(rc.b, input); err != nil {
		if e, ok := err.(merr.Error); ok {
			a.replyError(rc, e)
		} else {
			a.replyError(rc, merr.ErrDecodeInput{As: "WriteItem", Err: err})
		}
		return
	}

	// writeItem handles 3 requests, so figure out which metric to pass to
	// getTable (and other condition-related metrics for later)
	var op byte
	var m, mCond, mCondFail metrics.CounterType
	switch rc.op {
	case "PutItem":
		op = ddb.W_PUT
		m = metrics.ReqPut
		mCond = metrics.ReqPutCond
		mCondFail = metrics.ReqPutCondFail
	case "UpdateItem":
		op = ddb.W_UPD
		m = metrics.ReqUpdate
		mCond = metrics.ReqUpdateCond
		mCondFail = metrics.ReqUpdateCondFail
	case "DeleteItem":
		op = ddb.W_DEL
		m = metrics.ReqDelete
		mCond = metrics.ReqDeleteCond
		mCondFail = metrics.ReqDeleteCondFail
	}

	// 2. Get table and check that read-only=OFF; if nil, error already sent
	// to client. There's another "is the table writable?" check below. Same
	// as in getItem: &rc does not escape to heap, which is intentional,
	// because this rc is a copy from requestHandler -> f(rc).
	tbl := a.getTable(&rc, input.TableName, true, m)
	if tbl == nil {
		return
	}

	// 3. Return early if no provisioned capacity
	if !tbl.wcu() {
		a.replyError(rc, merr.ErrThrottled{tbl.tableName})
		return
	}

	// 4. Record nearly complete request time: parsing, lock waits, etc.
	var t0 time.Time
	if rc.rec {
		input.Rec = true
		t0 = time.Now()
		defer func() { tbl.tm.Record(metrics.TReqTableWrite, time.Since(t0).Microseconds()) }()
	}

	// 5. Get mode from config (static) or from migration guide.
	// Writes, modes, and migrations are more complex than read-only, which
	// getTable already checked. Reaching here means read-only=OFF but during
	// a migration roll it's possible read-only was turned ON just after the
	// check in getTable. In short, this is what WriteEnter() handles: if it
	// returns ok=true, then table is truly writable, else it's now read-only
	// (and subsequent writes will return early at getTable read-only=ON).
	mode := tbl.mode
	if tbl.mg != nil {
		var ok bool
		mode, ok = tbl.mg.WriteEnter()
		if !ok {
			a.replyError(rc, merr.ErrReadOnly{tbl.tableName})
			return
		}
		defer tbl.mg.WriteReturn()
	}

	// Signal SQL store to soft or hard delete based on mode and/or the
	// delay delete feature. This controls writes, but reads always check
	// column d because, for various reasons not stated here, this is the
	// safest approach.
	if op == ddb.W_DEL {
		input.SoftDelete = mode == config.MODE_1_BACKFILL || (mode >= config.MODE_4_SQL && tbl.keepDelete)
	}

	// -- Validate ----------------------------------------------------------

	// 6. Input-specific validations because client can send any JSON

	if err := input.PkItem().Validate(tbl.DDB.KeyCodes); err != nil {
		a.replyError(rc, merr.BadRequest(merr.B_INVALID, tbl.tableName, err.Error()))
		return
	}
	if !tbl.DDB.PrimaryKey.HasValues(input.PkItem()) {
		a.replyError(rc, merr.BadRequest(merr.B_MISSING_KEY, tbl.tableName, "primary key"))
		return
	}

	// Parse ConditionExpression and UpdateExpression, if any, to tokens.
	// Each storage engine translates the tokens into appropriate SQL.
	//
	// ~~ CRITICAL: ParseExpressions sets input.PK that SQL needs for LockRow
	pk := tbl.DDB.PrimaryKey
	if m, err := input.ParseExpressions(pk.PkName, pk.SkName); err != nil {
		a.replyError(rc, err)
		return
	} else if len(m) > 0 {
		tbl.tm.IncSet(m...)
	}
	if input.Condition != nil {
		tbl.tm.Inc(mCond)
	}
	if op == ddb.W_UPD && input.Update == nil {
		tbl.tm.Inc(metrics.ReqUpdateNoExpr)
		mlog.Warn(mlog.TABLE, tbl.tableName, "UpdateItem without update expression: %s", tbl.DDB.PrintKey(input.Key))
	}

	// -- Execute -----------------------------------------------------------

	var out *ddb.WriteItemOutput
	var werr merr.Error

	switch mode {
	case config.MODE_5_SQL, config.MODE_4_SQL: // write only SQL
		switch op {
		case ddb.W_PUT:
			out, werr = tbl.sqlStore.InsertOne(rc.ctx, input)
		case ddb.W_UPD:
			out, werr = tbl.sqlStore.UpdateOne(rc.ctx, input)
		case ddb.W_DEL:
			out, werr = tbl.sqlStore.DeleteOne(rc.ctx, input)
		}
	case config.MODE_1_BACKFILL, config.MODE_0_DDB: // write only DDB
		switch op {
		case ddb.W_PUT:
			out, werr = tbl.ddbClient.PutItem(rc.ctx, input)
		case ddb.W_UPD:
			out, werr = tbl.ddbClient.UpdateItem(rc.ctx, input)
		case ddb.W_DEL:
			out, werr = tbl.ddbClient.DeleteItem(rc.ctx, input)
		}
	default: // migration dual write
		input.Type = op
		out, werr = tbl.mg.TxW(rc.ctx, input)
	}

	if werr != nil {
		if _, ok := errors.AsType[merr.ErrConditionFails](werr); ok {
			tbl.tm.Inc(mCondFail)
		}
		a.replyError(rc, werr)
		return
	}

	// Unlike GetItem, WriteItem effectively always matches a row because
	// unconditional PutItem and UpdateItem insert or upsert, and any condition
	// must have passed else werr would have been non-nil. DeleteItem is a
	// minor exception not worth solving: deleting a non-existent item still
	// counts as +1 item written even though it was really a no-op; plus, this
	// is still captured by low-level metric SQLDeleteNop.
	tbl.tm.Inc(metrics.ItemsWritten)

	// Successful write (werr handled above); out == nil is typical because
	// there's no info to return, but nil JSON encodes to `null` which isn't
	// a valid DDB write response, hence WriteItemOK. out is non-nil when the
	// request includes ReturnValues.
	if out == nil {
		out = ddb.WriteItemOK
	}

	a.reply(rc, out)
}
