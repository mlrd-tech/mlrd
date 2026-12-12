// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

// Package errors provides mlrd errors that implement the Error interface.
// A mlrd error (merr) includes metadata needed for the HTTP reply, metrics,
// logging, and more.
package errors

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/mlrd-tech/mlrd/metrics"
	"github.com/mlrd-tech/mlrd/mlog"
)

type Error interface {
	error
	Meta() Meta
}

type Meta struct {
	TableName   string
	HTTPStatus  int
	Metric      metrics.CounterType
	Subsys      mlog.Subsys
	Silent      bool
	DataContext string
	Exception   string
}

// --------------------------------------------------------------------------

func Internal(err error, s mlog.Subsys, tableName string) ErrInternal {
	return ErrInternal{
		TableName: tableName,
		Msg:       err.Error(),
		Subsys:    s,
	}
}

type ErrInternal struct {
	TableName string
	Msg       string
	Subsys    mlog.Subsys
}

func (e ErrInternal) Error() string { return e.Msg }

func (e ErrInternal) Meta() Meta {
	return Meta{
		TableName:  e.TableName,
		Subsys:     e.Subsys,
		HTTPStatus: http.StatusInternalServerError,
		Exception:  "InternalServerError",
	}
}

// --------------------------------------------------------------------------

type ErrNotImplemented struct{}

func (e ErrNotImplemented) Error() string { return "operation not supported" }

func (e ErrNotImplemented) Meta() Meta {
	return Meta{
		Subsys:     mlog.API,
		HTTPStatus: http.StatusInternalServerError,
	}
}

type ErrProxy struct{ Err error }

func (e ErrProxy) Error() string { return e.Err.Error() }

func (e ErrProxy) Meta() Meta {
	return Meta{
		Subsys:     mlog.API,
		HTTPStatus: http.StatusBadGateway,
	}
}

// --------------------------------------------------------------------------

// ErrDDB is an error from DynamoDB. The HTTP status and response body are
// returned to the mlrd client as-is to preserve AWS-specific error info.
type ErrDDB struct {
	Op     string
	Err    error
	Code   int
	Body   []byte
	Header http.Header
}

func (e ErrDDB) Error() string { return fmt.Sprintf("DynamoDB %s error: %v", e.Op, e.Err) }

func (e ErrDDB) Meta() Meta {
	return Meta{
		Subsys:     mlog.DDB,
		HTTPStatus: e.Code,
		Metric:     metrics.ErrDDB, // only used here
		Silent:     strings.Contains(e.Err.Error(), "ConditionalCheckFailed"),
		Exception:  "ErrDDB",
	}
}
