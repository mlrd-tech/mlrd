// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/mlrd-tech/mlrd/config"
	"github.com/mlrd-tech/mlrd/ddb"
	merr "github.com/mlrd-tech/mlrd/errors"
	"github.com/mlrd-tech/mlrd/limit"
	"github.com/mlrd-tech/mlrd/metrics"
	"github.com/mlrd-tech/mlrd/migration"
)

func (a *API) query(rc requestContext) {
	// -- Prepare -----------------------------------------------------------

	input := new(ddb.Select)
	if err := json.Unmarshal(rc.b, input); err != nil {
		if e, ok := err.(merr.Error); ok {
			a.replyError(rc, e)
		} else {
			a.replyError(rc, merr.ErrDecodeInput{As: "QueryInput", Err: err})
		}
		return
	}

	m := metrics.ReqQuery
	if rc.op == `Scan` {
		input.Scan = true
		m = metrics.ReqScan
	}

	tbl := a.getTable(&rc, input.TableName, false, m)
	if tbl == nil {
		return
	}

	if !tbl.rcu() {
		a.replyError(rc, merr.ErrThrottled{tbl.tableName})
		return
	}

	var t0 time.Time
	if rc.rec {
		input.Rec = true
		t0 = time.Now()
		defer func() { tbl.tm.Record(metrics.TReqTableRead, time.Since(t0).Microseconds()) }()
	}

	mode := tbl.mode
	if tbl.mg != nil {
		mode = tbl.mg.ReadEnter()
	}

	// -- Validate ----------------------------------------------------------

	// Query and Scan can optionally use an index (default: primary key)
	pri := tbl.DDB.PrimaryKey
	idx := pri
	if input.IndexName != "" {
		var ok bool
		idx, ok = tbl.DDB.Indexes[input.IndexName]
		if !ok {
			a.replyError(rc, merr.BadRequest(merr.B_UNKNOWN_INDEX, tbl.tableName, input.IndexName))
			return
		}
		if input.Scan {
			tbl.tm.Inc(metrics.ReqScanIndex)
		} else {
			tbl.tm.Inc(metrics.ReqQueryIndex)
		}
	}

	// For Scan/Query, ParseExpression also validates the combinations of
	// Select, ProjectionExpression, and IndexName
	if m, err := input.ParseExpressions(idx); err != nil {
		a.replyError(rc, err)
		return
	} else if len(m) > 0 {
		tbl.tm.IncSet(m...)
	}

	// ~~ MUST TEST AFTER ParseExpressions
	// Query requires a key condition expression. (Scan doesn't use key cond.)
	// Check this after parsing expressions because ParseExpressions handles
	// legacy KeyConditions -> KeyConditionExpression translation. So if either
	// was set, this check will pass.
	if !input.Scan && input.KeyCond == nil {
		a.replyError(rc, merr.BadRequest(merr.B_NEED_KEY_COND, tbl.tableName, ""))
		return
	}

	// ExclusiveStartKey, if set, must provide values for the secondary index
	// and the primary key because the former isn't unique, so primary key
	// values are required to paginate through duplicate secondary index values.
	if key := input.ExclusiveStartKey; key != nil {
		valid := idx.HasValues(key) && pri.HasValues(key)
		if !valid {
			a.replyError(rc, merr.BadRequest(merr.B_MISSING_KEY, tbl.tableName, "ExclusiveStartKey"))
			return
		}
		if err := key.Validate(tbl.DDB.KeyCodes); err != nil {
			a.replyError(rc, merr.BadRequest(merr.B_INVALID, tbl.tableName, fmt.Sprintf("ExclusiveStartKey: %s", err)))
			return
		}
		if input.Scan {
			tbl.tm.Inc(metrics.ReqScanPage)
		} else {
			tbl.tm.Inc(metrics.ReqQueryPage)
		}
	}

	// Limit is *int32 in DDB but int in mlrd so 0 = not set/auto. mlrd also
	// limits the LIMIT because LIMIT > ~100k is unlikely to work on a real
	// production server.
	if input.Limit < 0 {
		a.replyError(rc, merr.BadRequest(merr.B_INVALID, tbl.tableName, "Limit < 0"))
		return
	}
	a.RLock()
	ti := a.tables[tbl.tableName]
	a.RUnlock()
	maxLimit := ti.tc.Limit.Int(limit.QueryLimitMax)
	if input.Scan {
		maxLimit = ti.tc.Limit.Int(limit.ScanLimitMax)
	}
	if input.Limit > maxLimit {
		a.replyError(rc, merr.BadRequest(merr.B_INVALID, tbl.tableName, fmt.Sprintf("Limit %d > max %d", input.Limit, maxLimit)))
		return
	}

	read2 := migration.READ2_NONE
	if tbl.mg != nil {
		read2 = tbl.mg.Read2(mode, input)
	}

	// -- Execute -----------------------------------------------------------

	var items []ddb.Item
	var out *ddb.SelectOutput
	var err merr.Error

	if mode >= config.MODE_3_PRE_SQL {
		res, err := tbl.sqlStore.Select(rc.ctx, input)
		if err != nil {
			a.replyError(rc, err)
			return
		}
		out = &ddb.SelectOutput{
			Items:            res.Items,
			Count:            res.Count,
			ScannedCount:     res.Count,
			LastEvaluatedKey: res.LastKey,
		}
	} else {
		if input.Scan {
			out, err = tbl.ddbClient.Scan(rc.ctx, input)
			if err != nil {
				a.replyError(rc, err)
				return
			}
		} else {
			out, err = tbl.ddbClient.Query(rc.ctx, input)
			if err != nil {
				a.replyError(rc, err)
				return
			}
		}
		items = out.Items

		if read2 != migration.READ2_NONE && len(items) > 0 {
			switch read2 {
			case migration.READ2_READFILL:
				for i := range items {
					tbl.mg.Readfill(rc.ctx, items[i])
				}
			case migration.READ2_SHADOW_READ:
				for i := range items {
					tbl.mg.ShadowRead(rc.ctx, items[i])
				}
			}
		}
	}

	a.reply(rc, out)
}
