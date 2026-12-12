// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package errors

import (
	"fmt"
	"net/http"

	"github.com/go-sql-driver/mysql"
	"github.com/mlrd-tech/mlrd/metrics"
	"github.com/mlrd-tech/mlrd/mlog"
)

func MySQLErrNo(err error, n int) bool {
	val, ok := err.(*mysql.MySQLError)
	if !ok {
		return false
	}
	return n == int(val.Number)
}

// ErrQuery is a general SQL query error including BEGIN/START TRANSACTION
// but _not_ COMMIT or ROLLBACK--these two are ErrTrx.
type ErrQuery struct {
	Err   error
	Query string
}

func (e ErrQuery) Error() string {
	// DO NOT print e.Query! It might contain real data, so it's set as
	// Meta.DataContext and printed only if the secure log flag is disabled.
	return fmt.Sprintf("query error: %v", e.Err)
}

func (e ErrQuery) Meta() Meta {
	return Meta{
		Subsys:      mlog.SQL,
		HTTPStatus:  http.StatusInternalServerError,
		Metric:      metrics.ErrSQL,
		DataContext: e.Query,
	}
}

// --------------------------------------------------------------------------

// ErrTrx is an error on COMMIT or ROLLBACK. It also raises a fault because
// commit/rollback isn't supposed to fail. BEGIN/START TRANSACTION is an
// ErrQuery because there's no harm when it fails--no work had been done yet.
type ErrTrx struct {
	Err       error
	Rollback  bool // false=error on commit
	During    string
	TableName string
}

func (e ErrTrx) Error() string {
	return fmt.Sprintf("trx error: %v", e.Err)
}

func (e ErrTrx) Meta() Meta {
	return Meta{
		Subsys:     mlog.SQL,
		HTTPStatus: http.StatusInternalServerError,
		Metric:     metrics.ErrSQLTrx,
	}
}

// --------------------------------------------------------------------------

// ErrRow is an SQL row as JSON encoding or decoding error. This can occur
// when encoding or decoding rows as items to/from the table.
type ErrRow struct {
	TableName   string
	Err         error
	As          string // what SQL was trying to do
	DataContext string //
	Encoding    bool   // true=json.Marshal, false=json.Unmarshal
	Metric      metrics.CounterType
}

func EncodeRow(err error, tableName, as string, data any) ErrRow {
	return rowError(err, tableName, as, data, true, metrics.ErrEncodeRow)
}

func DecodeRow(err error, tableName, as string, data any) ErrRow {
	return rowError(err, tableName, as, data, true, metrics.ErrDecodeRow)
}

func rowError(err error, tableName, as string, data any, encode bool, m metrics.CounterType) ErrRow {
	dataContext := ""
	if data != nil {
		dataContext = fmt.Sprintf("%#v", data)
	}
	return ErrRow{
		TableName:   tableName,
		Err:         err,
		As:          as,
		DataContext: dataContext,
		Encoding:    encode,
		Metric:      m,
	}
}

func (e ErrRow) Error() string {
	return fmt.Sprintf("%s: %s", e.As, e.Err.Error()) // Go json errors start with "json: error"
}

func (e ErrRow) Meta() Meta {
	return Meta{
		TableName:   e.TableName,
		Subsys:      mlog.SQL,
		Metric:      e.Metric,
		DataContext: e.DataContext,
		HTTPStatus:  http.StatusInternalServerError,
	}
}
