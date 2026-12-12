// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package errors

import (
	"cmp"
	"fmt"
	"net/http"

	"github.com/mlrd-tech/mlrd/expr"
	"github.com/mlrd-tech/mlrd/metrics"
	"github.com/mlrd-tech/mlrd/mlog"
)

const (
	B_INVALID        byte = iota // general validation error
	B_UNKNOWN_TABLE              // requested table not defined
	B_UNKNOWN_INDEX              // requested index not defined
	B_MISSING_KEY                // request/item missing key attribs/vals
	B_NEED_KEY_COND              // Query without KeyCond
	B_INVALID_SELECT             // invalid Scan/Query Select
	B_TOO_BIG                    // request/data > max size (bytes)
)

type ErrBadRequest struct {
	TableName  string
	Type       byte `json:"-"`
	Metric     metrics.CounterType
	Msg        string
	Subsys     mlog.Subsys
	Exception  string
	HTTPStatus int
}

func (e ErrBadRequest) Error() string { return e.Msg }

func (e ErrBadRequest) Meta() Meta {
	return Meta{
		HTTPStatus: cmp.Or(e.HTTPStatus, http.StatusBadRequest),
		TableName:  e.TableName,
		Metric:     e.Metric,
		Subsys:     e.Subsys,
		Exception:  e.Exception,
	}
}

func BadRequest(b byte, tableName, msg string) ErrBadRequest {
	e := ErrBadRequest{TableName: tableName}
	e.Subsys = mlog.TABLE
	e.Metric = metrics.ErrClient // might set specific client error below
	e.Exception = "ValidationException"
	e.HTTPStatus = http.StatusBadRequest
	switch b {
	case B_UNKNOWN_INDEX:
		e.Msg = "unknown index: " + msg
		e.Metric = metrics.ErrUnknownIndex
		e.Exception = "IndexNotFoundException"
	case B_UNKNOWN_TABLE:
		e.Msg = "unknown table: " + msg
		e.Metric = metrics.ErrUnknownTable
		e.Exception = "ResourceNotFoundException"
	case B_MISSING_KEY:
		e.Msg = "key missing attribute for " + msg
		e.Metric = metrics.ErrNoKeyValue
	case B_NEED_KEY_COND:
		e.Msg = "Query requires KeyConditionExpression (preferred) or KeyConditions (legacy)"
	case B_INVALID_SELECT:
		e.Msg = msg
	case B_TOO_BIG:
		e.Subsys = mlog.API
		e.Exception = ""
		e.Msg = msg
		e.HTTPStatus = http.StatusRequestEntityTooLarge
	default: // or B_INVALID:
		e.Msg = msg
	}
	return e
}

// --------------------------------------------------------------------------

type ErrExpr struct {
	Type string // expr.{COND|FILTER|KEY|PROJ|UPDATE}
	Expr string // expression string from client
	SQL  bool   // true on expr->SQL translation
	Err  error
}

func (e ErrExpr) Error() string {
	return fmt.Sprintf("%v: '%s': %v", e.Type, e.Expr, e.Err)
}

func (e ErrExpr) Meta() Meta {
	var m metrics.CounterType
	switch e.Type {
	case expr.COND:
		m = metrics.ErrExprCond
	case expr.FILTER:
		m = metrics.ErrExprFilter
	case expr.KEY:
		m = metrics.ErrExprKey
	case expr.PROJ:
		m = metrics.ErrExprProjection
	case expr.UPDATE:
		m = metrics.ErrExprUpdate
	}
	return Meta{
		Subsys:     mlog.EXPR,
		HTTPStatus: http.StatusBadRequest,
		Metric:     m,
	}
}

// --------------------------------------------------------------------------

type ErrConditionFails struct {
	Cond   string
	Metric metrics.CounterType
	Item   any `json:",omitempty"` // ReturnValuesOnConditionCheckFailure
	// Item must be ddb.Item, but this package can't import ddb because
	// that creates an import cycle. So instead, API.replyError presumes
	// Item.(ddb.Item).
}

func (e ErrConditionFails) Error() string {
	// Magic word "ConditionalCheckFailedException" must be included in error
	// message becuase that's how the blackbox tests identify this failure
	return fmt.Sprintf("ConditionalCheckFailedException: %s", e.Cond)
}

func (e ErrConditionFails) Meta() Meta {
	return Meta{
		Exception:  "ConditionalCheckFailedException",
		Subsys:     mlog.TABLE,
		HTTPStatus: http.StatusBadRequest,
		Metric:     e.Metric,
		Silent:     true,
	}
	// Silent because it's a quasi-error: in DDB, it's _returned_ as an
	// HTTP 400 "error", but it can also be expected by the client, so
	// it's not really an error in the normal sense. Moreover, this "error"
	// can occur very frequently, so don't flood the log--especially when
	// some customer pay (too much) for logging!
}

// --------------------------------------------------------------------------

// ErrDecodeInput is a JSON unmarshal error on the client input.
// Either the client send bad data, or there's an internal bug decoding
// the data. Former is presumed becuase the ddb.Item is generic.
type ErrDecodeInput struct {
	Err error
	As  string
}

func (e ErrDecodeInput) Error() string {
	return fmt.Sprintf("decode client data as %s: %s", e.As, e.Err) // Go json errors start with "json: error"
}

func (e ErrDecodeInput) Meta() Meta {
	return Meta{
		Subsys:     mlog.API,
		Metric:     metrics.ErrDecodeInput,
		HTTPStatus: http.StatusBadRequest,
	}
}

// --------------------------------------------------------------------------

type ErrReadOnly struct {
	TableName string
}

func (e ErrReadOnly) Error() string {
	return e.TableName + " table is read-only"
}

func (e ErrReadOnly) Meta() Meta {
	return Meta{
		Subsys:     mlog.API,
		HTTPStatus: http.StatusServiceUnavailable,
		Silent:     true,
	}
}

// --------------------------------------------------------------------------

type ErrThrottled struct {
	TableName string
}

func (e ErrThrottled) Error() string { return "provisioned capacity exceeded" }

func (e ErrThrottled) Meta() Meta {
	return Meta{
		Exception:  "ThrottlingException",
		TableName:  e.TableName,
		Subsys:     mlog.TABLE,
		HTTPStatus: http.StatusBadRequest,
		Silent:     true,
		Metric:     metrics.ErrThrottled,
	}
}
