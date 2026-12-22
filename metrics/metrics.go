// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

// Package metrics provides mlrd metrics (counters and gauges), recording, and
// reporting as OpenTelemetry. Metrics are not reported by default; to enable,
// set the metrics.endpoint in the sys config file or table config file.
package metrics

type GaugeType byte

const (
	Load GaugeType = iota
	TReq
	TReqBatchRead
	TReqBatchWrite

	numberOfSystemGauges // must be last
)

var SystemGaugeNames = map[GaugeType]string{
	Load:           "load",
	TReq:           "t_req",
	TReqBatchRead:  "t_req_batch_read",
	TReqBatchWrite: "t_req_batch_write",
}

const (
	TReqTableRead GaugeType = iota
	TReqTableWrite
	TSQLReadRow
	TSQLReadSet
	TSQLScan
	TSQLInsert
	TSQLUpdate
	TSQLDelete
	TDDBRead
	TDDBWrite

	numberOfTableGauges // must be last
)

var TableGaugeNames = map[GaugeType]string{
	TReqTableRead:  "t_req_table_read",
	TReqTableWrite: "t_req_table_write",
	TSQLReadRow:    "t_sql_read_row",
	TSQLReadSet:    "t_sql_read_set",
	TSQLScan:       "t_sql_scan",
	TSQLInsert:     "t_sql_insert",
	TSQLUpdate:     "t_sql_update",
	TSQLDelete:     "t_sql_delete",
	TDDBRead:       "t_ddb_read",
	TDDBWrite:      "t_ddb_write",
}

// --------------------------------------------------------------------------

type CounterType byte

const (
	SysReq CounterType = iota
	SysReqFwd
	SysReqCtrl
	SysErr
	SysErrHTTPRead
	SysErrHTTPWrite
	SysErrEncodeResponse
	SysPanic
	numberOfSystemCounters // must be last
)

var SystemCounterNames = map[CounterType]string{
	SysReq:               "req",
	SysReqFwd:            "req_fwd",
	SysReqCtrl:           "req_ctrl",
	SysErr:               "err",
	SysErrHTTPRead:       "err_http_read",
	SysErrHTTPWrite:      "err_http_write",
	SysErrEncodeResponse: "err_encode_response",
	SysPanic:             "panic",
}

const (
	ReqTable CounterType = iota

	ReqRead
	ReqGetOne
	ReqGetBatch
	ReqGetTrx
	ReqQuery
	ReqQueryIndex
	ReqQueryPage
	ReqScan
	ReqScanIndex
	ReqScanPage

	ReqWrite
	ReqPut
	ReqPutCond
	ReqPutCondFail
	ReqDelete
	ReqDeleteCond
	ReqDeleteCondFail
	ReqUpdate         // all updates
	ReqUpdateCond     // updates with conditions
	ReqUpdateCondFail // ... but fail
	ReqUpdateNoExpr   // update without update expr
	ReqWriteBatch
	ReqWriteTrx

	ItemsRead
	ItemsWritten

	SQLRead
	SQLReadRow
	SQLReadRowNop
	SQLReadSet
	SQLScan
	SQLScanIndex
	SQLScanFilter
	SQLScanKeyCond
	SQLScanNextPage
	SQLScanCount
	SQLScanNop
	SQLReadSnapshot

	SQLWrite
	SQLInsert
	SQLUpdate
	SQLUpsert
	SQLDelete
	SQLDeleteNop
	SQLInsertUC
	SQLInsertNE
	SQLUpdateEX
	SQLDeleteUC
	SQLCheckCond
	SQLItemNE

	DDBGetItem
	DDBPutItem
	DDBUpdateItem
	DDBDeleteItem
	DDBBatchGetItem
	DDBBatchWriteItem
	DDBQuery
	DDBScan
	DDBCtrl
	DDBFwd

	LegacyExprCond
	LegacyExprFilter
	LegacyExprKey
	LegacyExprProjection
	LegacyExprUpdate

	ProjectionNoAttribute
	ProjectionNotAList
	ProjectionListIndexOOB

	// ERR ORDER MATTERS: see API.replyError

	ErrTable // Rollup metric; don't inc directly
	ErrSQL
	ErrSQLTrx
	ErrReadfill
	ErrEncodeRow
	ErrDecodeRow
	ErrMetrics

	ErrClient // Rollup metric; don't inc directly
	ErrDecodeInput
	ErrNoKeyValue
	ErrExprCond
	ErrExprFilter
	ErrExprKey
	ErrExprProjection
	ErrExprUpdate
	ErrUnknownTable
	ErrUnknownIndex
	ErrThrottled

	ErrDDB // always merr.ErrDDB

	Panic

	numberOfTableCounters // must be last
)

var TableCounterNames = map[CounterType]string{
	ReqTable: "req_table",

	ReqRead:       "req_read",
	ReqGetBatch:   "req_get_batch",
	ReqGetTrx:     "req_get_trx",
	ReqGetOne:     "req_get_one",
	ReqQuery:      "req_query",
	ReqQueryIndex: "req_query_index",
	ReqQueryPage:  "req_query_page",
	ReqScan:       "req_scan",
	ReqScanIndex:  "req_scan_index",
	ReqScanPage:   "req_scan_page",

	ItemsRead:    "items_read",
	ItemsWritten: "items_written",

	SQLRead:         "sql_read",
	SQLReadRow:      "sql_read_row",
	SQLReadRowNop:   "sql_read_row_nop",
	SQLReadSet:      "sql_read_set",
	SQLScan:         "sql_scan",
	SQLScanIndex:    "sql_scan_index",
	SQLScanFilter:   "sql_scan_filter",
	SQLScanKeyCond:  "sql_scan_key_cond",
	SQLScanNextPage: "sql_scan_next_page",
	SQLScanCount:    "sql_scan_count",
	SQLScanNop:      "sql_scan_nop",
	SQLReadSnapshot: "sql_read_snapshot",

	ReqWrite:          "req_write",
	ReqWriteBatch:     "req_write_batch",
	ReqWriteTrx:       "req_write_trx",
	ReqPut:            "req_put",
	ReqPutCond:        "req_put_cond",
	ReqPutCondFail:    "req_put_cond_fail",
	ReqDelete:         "req_delete",
	ReqDeleteCond:     "req_delete_cond",
	ReqDeleteCondFail: "req_delete_cond_fail",
	ReqUpdate:         "req_update",
	ReqUpdateCond:     "req_update_cond",
	ReqUpdateCondFail: "req_update_cond_fail",
	ReqUpdateNoExpr:   "req_update_no_expr",

	SQLWrite:     "sql_write",
	SQLInsert:    "sql_insert",
	SQLUpdate:    "sql_update",
	SQLUpsert:    "sql_upsert",
	SQLDelete:    "sql_delete",
	SQLDeleteNop: "sql_delete_nop",
	SQLInsertUC:  "sql_insert_uc",
	SQLInsertNE:  "sql_insert_ne",
	SQLUpdateEX:  "sql_update_ex",
	SQLDeleteUC:  "sql_delete_uc",
	SQLCheckCond: "sql_check_cond",
	SQLItemNE:    "sql_item_ne",

	DDBGetItem:        "ddb_get_item",
	DDBPutItem:        "ddb_put_item",
	DDBUpdateItem:     "ddb_update_item",
	DDBDeleteItem:     "ddb_delete_item",
	DDBBatchGetItem:   "ddb_batch_get_item",
	DDBBatchWriteItem: "ddb_batch_write_item",
	DDBQuery:          "ddb_query",
	DDBScan:           "ddb_scan",
	DDBCtrl:           "ddb_ctrl",
	DDBFwd:            "ddb_fwd",

	LegacyExprCond:       "legacy_expr_cond",
	LegacyExprFilter:     "legacy_expr_filter",
	LegacyExprKey:        "legacy_expr_key",
	LegacyExprProjection: "legacy_expr_projection",
	LegacyExprUpdate:     "legacy_expr_update",

	ProjectionNoAttribute:  "projection_no_attribute",
	ProjectionNotAList:     "projection_not_a_list",
	ProjectionListIndexOOB: "projection_list_index_oob",

	ErrTable:     "err_table",
	ErrSQL:       "err_sql",
	ErrSQLTrx:    "err_sql_trx",
	ErrReadfill:  "err_readfill",
	ErrEncodeRow: "err_encode_row",
	ErrDecodeRow: "err_decode_row",
	ErrMetrics:   "err_metrics",

	ErrClient:         "err_client",
	ErrDecodeInput:    "err_decode_input",
	ErrNoKeyValue:     "err_no_key_value",
	ErrExprCond:       "err_expr_cond",
	ErrExprFilter:     "err_expr_filer",
	ErrExprKey:        "err_expr_key",
	ErrExprProjection: "err_expr_projection",
	ErrExprUpdate:     "err_expr_update",
	ErrUnknownTable:   "err_unknown_table",
	ErrUnknownIndex:   "err_unknown_index",
	ErrThrottled:      "err_throttled",

	ErrDDB: "err_ddb",
	Panic:  "panic",
}

const (
	SystemGaugeCount   = int(numberOfSystemGauges)
	SystemCounterCount = int(numberOfSystemCounters)
	TableGaugeCount    = int(numberOfTableGauges)
	TableCounterCount  = int(numberOfTableCounters)
)
