// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

// Package API provides the core mlrd runtime and HTTP server. The API singleton
// is created and run in bin/mlrd/main.go.
package api

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"net"
	"net/http"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb"

	"github.com/mlrd-tech/mlrd"
	"github.com/mlrd-tech/mlrd/bg"
	"github.com/mlrd-tech/mlrd/config"
	"github.com/mlrd-tech/mlrd/db"
	"github.com/mlrd-tech/mlrd/ddb"
	merr "github.com/mlrd-tech/mlrd/errors"
	"github.com/mlrd-tech/mlrd/ff"
	"github.com/mlrd-tech/mlrd/limit"
	"github.com/mlrd-tech/mlrd/metrics"
	"github.com/mlrd-tech/mlrd/migration"
	"github.com/mlrd-tech/mlrd/mlog"
	"github.com/mlrd-tech/mlrd/mysql"
)

// tableInfo contains everything related to a successfully initialized table.
type tableInfo struct {
	tbl      *table
	tc       *config.Table
	bg       *bg.JobRunner
	reqNo    *atomic.Uint64
	ctrl     db.Controller
	shutdown []func(context.Context) error
}

// table is a table that mlrd has loaded and is available to clients by name.
// This is the main struct that represents a table, and it's used only in this
// package. Other packages are passed fields as needed. All fields are required
// and must not be nil except sqlStore and ddbClient, which depend on the mode
// (e.g. sqlStore is nil in mode 0 [ddb]). A table is allocated only once and
// initialized by initTable. Tables are shared-nothing and fully independent.
type table struct {
	tableName  string            // 16 config.Table.DDB.TableName
	mg         migration.Guide   // 16
	readOnly   *atomic.Bool      //  8
	sqlStore   *mysql.Store      //  8 optional
	ddbClient  *ddb.Client       //  8 optional
	DDB        *ddb.Table        //  8 config.Table.DDB
	tm         *metrics.Recorder //  8
	rcu        func() bool       //  8
	wcu        func() bool       //  8
	mode       byte              //  1
	keepDelete bool              //  1
	// ------------------ padding    6
	// -------------------- TOTAL = 96 bytes
}

func newTable(tc *config.Table) *table {
	return &table{
		readOnly: new(atomic.Bool),
		DDB:      tc.DDB,
		// tm set by initTable
		// sqlStore set by initTable
		// ddbClient set by initTable
		tableName: tc.DDB.TableName,
		// --
		rcu: noLimit,
		wcu: noLimit,
		// mg set by initTable
		mode:       tc.Mode, // config step (cs)
		keepDelete: false,
	}
}

func noLimit() bool { return true }

type API struct {
	Done chan string
	mctx context.Context // mlrd.Ctx if not test
	sys  *config.Sys     // system config
	// --
	*sync.RWMutex // guards tables
	tables        map[string]tableInfo
	// --
	sysMetrics     *metrics.Recorder
	srv            *http.Server
	tblAdmin       db.TableAdmin
	ddbAdmin       *dynamodb.Client
	ctrlLock       *sync.Mutex
	proxyURL       string
	maxRequestSize int64
}

const CLEAN_SHUTDOWN = "HTTP server stopped"

var (
	RequestNo      = new(atomic.Uint64)
	data           = map[string]func(requestContext){}
	ctrl           = map[string]func(requestContext){}
	proxy          = map[string]func(http.ResponseWriter, *http.Request, io.Reader){}
	DefaultTimeout = 10 * time.Second
)

var started time.Time

func NewAPI(mctx context.Context, sys *config.Sys, configs map[string]*config.Table) *API {
	tables := map[string]tableInfo{}
	for tableName, tc := range configs {
		tables[tableName] = tableInfo{tc: tc}
	}
	return &API{
		mctx:     mctx,
		sys:      sys,
		RWMutex:  &sync.RWMutex{},
		ctrlLock: &sync.Mutex{},
		tables:   tables,
		Done:     make(chan string, 1),
	}
}

func (a *API) Start(initCheck bool) (chan string, error) {
	a.ctrlLock.Lock()
	defer a.ctrlLock.Unlock()
	mlog.Debug(mlog.INIT, "", "api.API.Start: %v", a.sys.API)

	ctx, cancel := context.WithTimeout(context.Background(), 9*time.Second)
	defer cancel()

	if tblAdmin := a.sys.TableAdmin; tblAdmin != nil {
		if tblAdmin.AWS != nil {
			mlog.Debug(mlog.INIT, "", "ddb control client")
			cc, url, err := ddb.NewCtrlClient(ctx, *tblAdmin.AWS)
			if err != nil {
				return nil, err
			}
			a.ddbAdmin = cc
			a.proxyURL = url
		}
		if tblAdmin.SQL != nil {
			mlog.Debug(mlog.INIT, "", "sql control client")
			var err error
			a.tblAdmin, err = mysql.NewTableAdmin(*tblAdmin.SQL)
			if err != nil {
				return nil, err
			}
		}
	} else {
		mlog.Info(mlog.INIT, "", "CreateTable disabled")
	}

	// ----------------------------------------------------------------------
	// Metrics

	a.sysMetrics = metrics.NewRecorder(true, !a.sys.Metrics.Enabled(), &a.sys.Metrics, "")
	if a.sys.Metrics.Enabled() {
		r := metrics.Reporter{
			R:    a.sysMetrics,
			Freq: a.sys.Metrics.D,
		}
		if err := r.Start(a.mctx); err != nil {
			return nil, err
		}
	} else {
		mlog.Info(mlog.INIT, "", "system metrics disabled")
	}

	//-----------------------------------------------------------------------
	// Tables

	for tableName, ti := range a.tables {
		if err := a.initTable(ctx, ti.tc); err != nil {
			return nil, fmt.Errorf("failed to initialize table %s: %s", tableName, err)
		}
	}

	if initCheck {
		return nil, nil // success: all tables initialized ok
	}

	// ----------------------------------------------------------------------
	// HTTP server

	// Single table
	data["GetItem"] = a.getItem
	data["PutItem"] = a.writeItem
	data["UpdateItem"] = a.writeItem
	data["DeleteItem"] = a.writeItem
	data["Query"] = a.query
	data["Scan"] = a.query
	// Batch
	data["BatchGetItem"] = a.batchGetItem
	data["BatchWriteItem"] = a.batchWriteItem
	// Control plane
	ctrl["ListTables"] = a.listTables
	ctrl["DescribeTable"] = a.describeTable
	ctrl["DeleteTable"] = a.deleteTable
	ctrl["CreateTable"] = a.createTable

	for _, op := range notSupported {
		proxy[op] = a.proxy
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/", a.requestHandler)
	mux.HandleFunc("GET /status", a.statusHandler)
	mux.HandleFunc("/table/{tableName}/read-only", a.readonlyHandler)
	a.srv = &http.Server{
		Addr:              a.sys.API.Addr,
		Handler:           mux,
		ReadHeaderTimeout: 4 * time.Second,
		ReadTimeout:       a.sys.Timeout["http_read"].D,
		WriteTimeout:      a.sys.Timeout["http_write"].D,
	}

	a.maxRequestSize = a.sys.Limit.Get(limit.RequestSize)

	// Bind port in lieu of PID file
	var ln net.Listener
	var err error
	if a.sys.API.TLS.Set() {
		// Validated in API.Finalize, but files are re-read here so can still fail
		var tlsCfg *tls.Config
		tlsCfg, err = a.sys.API.TLS.LoadServer()
		if err != nil {
			return nil, fmt.Errorf("api.tls: %w", err)
		}
		ln, err = tls.Listen("tcp", a.sys.API.Addr, tlsCfg)
	} else {
		ln, err = net.Listen("tcp", a.sys.API.Addr)
	}
	if err != nil {
		return nil, fmt.Errorf("bind %s failed: %s (another mlrd might be running)", a.sys.API.Addr, err)
	}
	go func() {
		reason := "unknown"
		defer func() {
			ln.Close()
			a.Done <- reason
			close(a.Done)
		}()
		err := a.srv.Serve(ln)
		if err != nil && err != http.ErrServerClosed {
			reason = fmt.Sprintf("HTTP server error: %s", err)
		} else {
			reason = CLEAN_SHUTDOWN
		}
	}()

	started = time.Now()
	mlog.Info(mlog.INIT, "", "API online: %s", a.sys.API.Addr)
	return a.Done, nil
}

func (a *API) Stop(ctx context.Context, reason string) error {
	mlog.Warn(mlog.API, "", "shutdown: %s", reason)
	err := a.srv.Shutdown(ctx)

	a.ctrlLock.Lock()
	// DO NOT UNLOCK! Once API.Stop is called, no more table modifications
	// are allowed. This blocks createTable and deleteTable from starting,
	// or blocks API.Stop until those two have finished.

	// Copy shutdown funcs under lock but call them without the lock because
	// they might wait on work that needs the lock (e.g. a TTL purge calls
	// InternalWrite, which takes a.RLock)
	shutdown := map[string][]func(context.Context) error{}
	a.RLock()
	for tableName, ti := range a.tables {
		shutdown[tableName] = ti.shutdown
	}
	a.RUnlock()
	for tableName, funcs := range shutdown {
		for _, f := range funcs {
			if err := f(ctx); err != nil {
				mlog.Warn(mlog.API, tableName, "shutdown: %s", err)
			}
		}
	}
	mlog.Warn(mlog.API, "", "shutdown complete")
	return err
}

// requestContext is one client request (e.g. GetItem), primarily created by
// requestHandler. It's hyper-optimized for size and stack allocation because
// one is created for every request. As such, it's passed by value not pointer.
// Although getTable takes *requestContext, that copy does not escape to heap
// (go build -gcflags='-m' .). Normally all fields are required to be non-nil,
// but tbl can be nil for various reasons: internal error, non-table requests,
// error decoding b (so table name can't be determined), and so.
type requestContext struct {
	ctx context.Context     // 16 -- sys.timeout.data_request
	w   http.ResponseWriter // 16 -- for reply and replyError
	tbl *table              // 16 -- everything handler will need
	op  string              // 16 -- GetItem, PutItem, etc.
	b   []byte              // 24 -- raw bytes from client
	rec bool                //  1 -- record exec time?
	// ------------- padding    7
	// --------------- TOTAL = 96 bytes
}

func (a *API) requestHandler(w http.ResponseWriter, r *http.Request) {
	a.sysMetrics.Inc(metrics.SysReq)
	a.sysMetrics.Adjust(metrics.Load, 1)
	defer a.sysMetrics.Adjust(metrics.Load, -1)

	rc := requestContext{w: w}
	var err error
	r.Body = http.MaxBytesReader(w, r.Body, a.maxRequestSize)
	rc.b, err = io.ReadAll(r.Body)
	r.Body.Close()
	if err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			a.replyError(rc, merr.BadRequest(merr.B_TOO_BIG, "", fmt.Sprintf("request too big: >%d bytes", a.maxRequestSize)))
		} else {
			a.sysErr(rc, fmt.Errorf("HTTP read: %s", err), metrics.SysErrHTTPRead)
		}
		return
	}

	rn := RequestNo.Add(1)
	rec := rn%a.sys.Metrics.Sampling.ResponseTime == 0
	var t0 time.Time
	if rec {
		t0 = time.Now()
		defer func() { a.sysMetrics.Record(metrics.TReq, time.Since(t0).Microseconds()) }()
	}

	defer func() {
		if err := recover(); err != nil {
			mlog.Error(mlog.API, "", "PANIC: %v: %s", err, debug.Stack())
			a.sysErr(rc, fmt.Errorf("panic: %s", err), metrics.SysPanic)
		}
	}()

	target := r.Header.Get("X-Amz-Target") // DynamoDB_20120810.BatchGetItem
	_, rc.op, _ = strings.Cut(target, ".")
	if p := proxy[rc.op]; p != nil {
		a.sysMetrics.Inc(metrics.SysReqFwd)
		p(w, r, bytes.NewReader(rc.b))
		return
	}

	ctrlOp := false
	f := data[rc.op]
	if f == nil {
		f = ctrl[rc.op]
		if f == nil {
			a.replyError(rc, merr.ErrNotImplemented{})
			return
		}
		ctrlOp = true
		a.sysMetrics.Inc(metrics.SysReqCtrl)
	}

	timeout := DefaultTimeout
	if ctrlOp {
		if d, ok := a.sys.Timeout["control_request"]; ok {
			timeout = d.D
		}
	} else {
		if d, ok := a.sys.Timeout["data_request"]; ok {
			timeout = d.D
		}
	}
	var cancel context.CancelFunc
	rc.ctx, cancel = context.WithTimeout(a.mctx, timeout)
	defer cancel()

	f(rc)
}

// getTable checks that the table exist and is writable. On success, it sets
// rc.tbl and rc.rec, increments table request metrics, and returns the table
// struct. Else it sends an error reply to the client and returns nil, and the
// caller must return.
//
// Every data request handler method (e.g. getItem, writeItem, etc.) calls this
// method immediately after decoding the input, which provides the table name.
//
// As noted on requestContext, the pointer here does not make rc escape to heap
// because the caller (e.g. GetItem) has a local copy that doesn't outlive its
// stack. This is intentional for performance!
func (a *API) getTable(rc *requestContext, tableName string, write bool, m metrics.CounterType) *table {
	a.RLock()
	ti, ok := a.tables[tableName]
	a.RUnlock()
	if !ok || ti.tbl == nil {
		a.replyError(*rc, merr.BadRequest(merr.B_UNKNOWN_TABLE, "", tableName))
		return nil
	}
	rc.tbl = ti.tbl
	if write {
		rc.tbl.tm.Inc3(metrics.ReqTable, metrics.ReqWrite, m)
		if rc.tbl.readOnly.Load() {
			a.replyError(*rc, merr.ErrReadOnly{rc.tbl.tableName})
			return nil
		}
	} else {
		rc.tbl.tm.Inc3(metrics.ReqTable, metrics.ReqRead, m)
	}
	rn := ti.reqNo.Add(1)
	rc.rec = rn%ti.tc.Metrics.Sampling.ResponseTime == 0
	return rc.tbl
}

func (a *API) reply(rc requestContext, res any) {
	// Convert SQL sets to DDB sets
	switch r := res.(type) {
	case *ddb.GetItemOutput:
		r.Item.ConvertSets()
	case *ddb.BatchGetItemOutput:
		for tableName := range r.Responses {
			for i := range r.Responses[tableName] {
				r.Responses[tableName][i].ConvertSets()
			}
		}
	case *ddb.SelectOutput:
		for i := range r.Items {
			r.Items[i].ConvertSets()
		}
	case *ddb.WriteItemOutput: // ReturnValues
		r.Attributes.ConvertSets()
	case *ddb.BatchWriteItemOutput:
		for _, writes := range r.UnprocessedItems {
			for i := range writes {
				if writes[i].Put != nil {
					writes[i].Put.Item.ConvertSets()
				}
			}
		}
	}

	bytes, err := json.Marshal(res)
	if err != nil {
		a.sysErr(rc, err, metrics.SysErrEncodeResponse)
		return
	}

	rc.w.Header().Set("Content-Type", "application/json")
	rc.w.Header().Set("x-amz-crc32", fmt.Sprintf("%d", crc32.Checksum(bytes, crc32.IEEETable)))
	if _, err := rc.w.Write(bytes); err != nil {
		rc.w = nil // no reply, just log error
		a.sysErr(rc, err, metrics.SysErrHTTPWrite)
	}
}

/*
	{
	  "__type":"com.amazonaws.dynamodb.v20120810#ConditionalCheckFailedException",
	  "Item":{"Title":{"S":"OK Computer"},...},
	  "Message":"The conditional request failed"
	}
*/
type errResponse struct {
	Item    ddb.Item `json:",omitempty"` // ReturnValuesOnConditionCheckFailure
	Type    string   `json:"__type"`
	Message string   `json:"message"`
}

func (a *API) replyError(rc requestContext, e merr.Error) {
	var tc *config.Table
	var tm *metrics.Recorder
	if rc.tbl != nil {
		a.RLock()
		tc = a.tables[rc.tbl.tableName].tc
		a.RUnlock()
		tm = rc.tbl.tm
	}
	meta := e.Meta()

	// Table name from meta takes precedence because it might be a
	// multi-table request (e.g. BatchGetItem). Else, if it's a single-table
	// request, rc.tc will be set and contain the table name. Else, it's
	// either a control op (e.g. ListTables) or a sys error that occurred
	// before or after figuring out the table name (e.g. HTTP read error).
	tableName := meta.TableName
	if tableName == "" && tc != nil {
		tableName = tc.DDB.TableName
	}

	// Log the error if s not a silent error like ErrThrottled
	logFmt := "%s"
	if !meta.Silent {
		if meta.DataContext == "" {
			mlog.Error(meta.Subsys, tableName, logFmt, e.Error())
		} else {
			safeLogging := tc != nil && tc.Flags.Enabled(ff.SAFE_LOGGING)
			if safeLogging {
				mlog.Error(meta.Subsys, tableName, logFmt+": data context: REDACTED", e.Error())
			} else {
				mlog.Error(meta.Subsys, tableName, logFmt+": data context: %s", e.Error(), meta.DataContext)
			}
		}
	}

	// Increment table error metrics, if there's a table
	// Errors are generic (ErrTable, ErrClient, ErrDB) or specific + generic.
	// A specific err is > than its generic rollup metric and < next generic
	// rollup metric because errors are ordered in metrics/metrics.go. ErrDDB
	// is currently only generic, all errors from DDB.
	m := meta.Metric
	tableErr := m >= metrics.ErrTable && m < metrics.ErrClient
	clientErr := m >= metrics.ErrClient && m < metrics.ErrDDB
	ddbErr := m == metrics.ErrDDB
	if tm != nil {
		switch {
		case tableErr:
			if m > metrics.ErrTable {
				tm.Inc2(m, metrics.ErrTable) // m=specific + generic
			} else {
				tm.Inc(m) // generic table error
			}
		case clientErr:
			if m > metrics.ErrClient {
				tm.Inc2(m, metrics.ErrClient) // m=specific + generic
			} else {
				tm.Inc(m) // generic client error
			}
		case ddbErr:
			tm.Inc(m) // all errors from DDB
		}
	}

	if ir, ok := rc.w.(*InternalResponse); ok {
		ir.Err = e
	}

	// HTTP response
	code := meta.HTTPStatus
	var respBody []byte
	if ddbErr && code != 0 {
		// Mirror DDB error to client
		d := e.(merr.ErrDDB)
		respBody = d.Body
		for k, vals := range d.Header {
			for _, val := range vals {
				rc.w.Header().Set(k, val)
			}
		}
	} else {
		if ddbErr && code == 0 {
			code = http.StatusInternalServerError // ddb.recHTTP.Do error, not an HTTP response
		} else if code == 0 {
			panic(fmt.Sprintf("%T does not set HTTPStatus code", e))
		}

		ddbException := "Error"
		if meta.Exception != "" {
			ddbException = meta.Exception
		}
		er := errResponse{
			Type:    "mlrd#" + ddbException,
			Message: e.Error(),
		}
		if condFail, ok := e.(merr.ErrConditionFails); ok {
			if condFail.Item != nil {
				er.Item = condFail.Item.(ddb.Item)
				er.Item.ConvertSets()
			}
		}
		respBody, _ = json.Marshal(er)
	}
	rc.w.WriteHeader(code)
	if _, err := rc.w.Write(respBody); err != nil {
		rc.w = nil // no reply, just log error
		a.sysErr(rc, err, metrics.SysErrHTTPWrite)
	}
}

func (a *API) sysErr(rc requestContext, err error, m metrics.CounterType) {
	mlog.Error(mlog.API, "", "sysErr: %s", err)
	a.sysMetrics.Inc2(metrics.SysErr, m)

	if rc.w == nil {
		return
	}

	rc.w.WriteHeader(http.StatusInternalServerError)
	er := errResponse{
		Type:    "mlrd#InternalServerError",
		Message: err.Error(),
	}
	bytes, err := json.Marshal(er)
	if err != nil {
		a.sysMetrics.Inc2(metrics.SysErr, metrics.SysErrEncodeResponse)
		mlog.Error(mlog.API, "", "sysErr: json.Marshal: %s", err)
		return
	}
	if _, err := rc.w.Write(bytes); err != nil {
		a.sysMetrics.Inc2(metrics.SysErr, metrics.SysErrHTTPWrite)
		mlog.Error(mlog.API, "", "sysErr: http.Write: %s", err)
	}
}

func (a *API) readonlyHandler(w http.ResponseWriter, r *http.Request) {
	rc := requestContext{w: w}

	tableName := r.PathValue("tableName")
	a.RLock()
	ti, ok := a.tables[tableName]
	a.RUnlock()
	if !ok || ti.tbl == nil {
		a.replyError(rc, merr.BadRequest(merr.B_UNKNOWN_TABLE, "", tableName))
		return
	}
	tbl := ti.tbl
	switch r.Method {
	case "GET":
		ro := 0
		if tbl.readOnly.Load() { // ON
			ro = 1
		}
		fmt.Fprint(w, ro)
	case "PUT", "POST":
		q := r.URL.Query()
		enable := q.Has("ON") || q.Has("on")
		disable := q.Has("OFF") || q.Has("off")

		_, err := io.ReadAll(r.Body)
		r.Body.Close()
		if err != nil {
			a.sysErr(rc, fmt.Errorf("HTTP read: %s", err), metrics.SysErrHTTPRead)
			return
		}
		if enable {
			tbl.readOnly.Store(true)
			mlog.Warn(mlog.TABLE, tableName, "read-only ON")
		} else if disable {
			tbl.readOnly.Store(false)
			mlog.Warn(mlog.TABLE, tableName, "read-only OFF")
		} else {
			a.replyError(rc, merr.ErrBadRequest{
				TableName: tableName,
				Msg:       "invalid query: must be ?on or ?off",
				Subsys:    mlog.API,
			})
		}
	case "DELETE":
		tbl.readOnly.Store(false)
		mlog.Warn(mlog.TABLE, tableName, "read-only OFF")
	}
}

func (a *API) statusHandler(w http.ResponseWriter, r *http.Request) {
	type tblstatus struct {
		Mode     string `json:"mode"`
		Status   string `json:"status"`
		ReadOnly bool   `json:"read_only"`
	}
	tables := map[string]tblstatus{}
	a.RLock()
	for tableName, ti := range a.tables {
		tables[tableName] = tblstatus{
			Mode:     config.ModeName[ti.tbl.mode],
			ReadOnly: ti.tbl.readOnly.Load(),
		}
	}
	a.RUnlock()
	status := map[string]any{
		"version": mlrd.VERSION,
		"tables":  tables,
		"started": fmt.Sprintf("%s", started.Format(time.RFC3339)),
		"uptime":  fmt.Sprintf("%d", int(time.Since(started).Seconds())),
	}
	a.reply(requestContext{w: w}, status)
}

func (a *API) Metrics(tableName string) *metrics.Recorder { return a.tables[tableName].tbl.tm }

func (a *API) Migration(tableName string) migration.Guide { return a.tables[tableName].tbl.mg }

func (a *API) InternalWrite(ctx context.Context, input *ddb.WriteItem) merr.Error {
	bytes, err := json.Marshal(input)
	if err != nil {
		return merr.Internal(err, mlog.API, "")
	}
	op := ""
	switch input.Type {
	case ddb.W_PUT:
		op = "PutItem"
	case ddb.W_DEL:
		op = "DeleteItem"
	case ddb.W_UPD:
		op = "UpdateItem"
	default:
		return merr.Internal(fmt.Errorf("invalid input.Type: %v", input.Type), mlog.API, "")
	}

	a.RLock()
	ti, ok := a.tables[input.TableName]
	a.RUnlock()
	if !ok {
		return merr.BadRequest(merr.B_UNKNOWN_TABLE, "", input.TableName)
	}
	w := &InternalResponse{}
	rc := requestContext{
		b:   bytes,
		ctx: ctx,
		op:  op,
		tbl: ti.tbl,
		w:   w,
	}
	a.writeItem(rc)
	if w.Err != nil {
		return w.Err
	}
	if w.Status != http.StatusOK {
		return merr.Internal(fmt.Errorf("HTTP status %d: %s", w.Status, string(w.Body)), mlog.API, input.TableName)
	}
	return nil
}

type InternalResponse struct {
	Status int
	Body   []byte
	h      http.Header
	Err    merr.Error
}

var _ http.ResponseWriter = &InternalResponse{}

func (w *InternalResponse) Header() http.Header {
	if w.h == nil {
		w.h = http.Header{}
	}
	return w.h
}

func (w *InternalResponse) WriteHeader(statusCode int) {
	w.Status = statusCode
}

func (w *InternalResponse) Write(b []byte) (int, error) {
	// "If WriteHeader is not called explicitly, the first call to Write
	// will trigger an implicit WriteHeader(http.StatusOK)."
	// https://pkg.go.dev/net/http#ResponseWriter.WriteHeader
	if w.Status == 0 {
		w.Status = http.StatusOK
	}
	w.Body = b
	return len(b), nil
}
