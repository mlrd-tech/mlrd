// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"time"

	"github.com/mlrd-tech/mlrd/config"
	"github.com/mlrd-tech/mlrd/ddb"
	merr "github.com/mlrd-tech/mlrd/errors"
	"github.com/mlrd-tech/mlrd/metrics"
	"github.com/mlrd-tech/mlrd/migration"
)

func (a *API) getItem(rc requestContext) {
	// -- Prepare -----------------------------------------------------------

	// 1. Decode raw bytes from client
	input := new(ddb.GetItemInput)
	if err := json.Unmarshal(rc.b, input); err != nil {
		a.replyError(rc, merr.ErrDecodeInput{As: "GetItemInput", Err: err})
		return
	}

	// 2. Get table; if nil, error already sent to client. Performance note:
	// &rc does not escape to heap, which is intentional, because this rc is
	// a copy from requestHandler -> f(rc).
	tbl := a.getTable(&rc, nilstr(input.TableName), false, metrics.ReqGetOne)
	if tbl == nil {
		return
	}

	// 3. Return early if no provisioned capacity
	if !tbl.rcu() {
		a.replyError(rc, merr.ErrThrottled{tbl.tableName})
		return
	}

	// 4. Record nearly complete request time: parsing, lock waits, etc.
	// rc.rec is set by getTable. input.Rec=true makes the SQL store record
	// its exec time, too.
	var t0 time.Time
	if rc.rec {
		input.Rec = true
		t0 = time.Now()
		defer func() { tbl.tm.Record(metrics.TReqTableRead, time.Since(t0).Microseconds()) }()
	}

	// 5. Get mode from config (static) or from migration guide (dynamically
	// and atomically). During a migration roll this can change between reads,
	// but it cannot change during this read.
	mode := tbl.mode
	if tbl.mg != nil {
		mode = tbl.mg.ReadEnter()
	}

	// -- Validate ----------------------------------------------------------

	// 6. Input-specific validations because client can send any JSON;
	// no guarantee it's a valid DDB request. Official DDB SDKs generally
	// won't allow invalid requests, but can't rely on that here.

	if err := input.Key.Validate(tbl.DDB.KeyCodes); err != nil {
		a.replyError(rc, merr.BadRequest(merr.B_INVALID, tbl.tableName, err.Error()))
		return
	}
	if !tbl.DDB.PrimaryKey.HasValues(input.Key) {
		a.replyError(rc, merr.BadRequest(merr.B_MISSING_KEY, tbl.tableName, "primary key"))
		return
	}

	// Parse ProjectionExpression, or convert legacy param AttributesToGet to
	// projection expression, then check for 2nd read (readfill or shadow read)
	// if migrating. Read2 might modify the projection, so ParseProjection must
	// be called first.
	if legacy, err := input.ParseProjection(); err != nil {
		a.replyError(rc, err)
		return
	} else if legacy {
		tbl.tm.Inc(metrics.LegacyExprProjection)
	}
	read2 := migration.READ2_NONE
	if tbl.mg != nil {
		read2 = tbl.mg.Read2(mode, input)
	}

	// -- Execute -----------------------------------------------------------

	var out *ddb.GetItemOutput
	var err merr.Error

	if mode >= config.MODE_3_PRE_SQL { // read only SQL
		item, err := tbl.sqlStore.GetOne(rc.ctx, input)
		if err != nil {
			a.replyError(rc, err)
			return
		}
		out = &ddb.GetItemOutput{
			Item: item,
		}
	} else { // read only DDB
		out, err = tbl.ddbClient.GetItem(rc.ctx, input)
		if err != nil {
			a.replyError(rc, err)
			return
		}
		if read2 != migration.READ2_NONE && len(out.Item) > 0 {
			switch read2 {
			case migration.READ2_READFILL:
				tbl.mg.Readfill(rc.ctx, out.Item)
			case migration.READ2_SHADOW_READ:
				tbl.mg.ShadowRead(rc.ctx, out.Item)
			}
		}
	}

	// GetItem doesn't have to match an item, so an item was read only if
	// there's actually an item
	if len(out.Item) > 0 {
		tbl.tm.Inc(metrics.ItemsRead)
	}
	a.reply(rc, out)
}

func nilstr(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
