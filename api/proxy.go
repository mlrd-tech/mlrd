// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"time"

	"github.com/mlrd-tech/mlrd/config"
	merr "github.com/mlrd-tech/mlrd/errors"
	"github.com/mlrd-tech/mlrd/metrics"
)

var ProxyClient = &http.Client{
	Timeout: 5 * time.Second,
	Transport: &http.Transport{
		MaxIdleConns:        10,
		MaxIdleConnsPerHost: 10,
		IdleConnTimeout:     5 * time.Minute,
	},
}

// Hop-by-hop headers. These are removed when sent to the backend.
// http://www.w3.org/Protocols/rfc2616/rfc2616-sec13.html
var hopHeaders = []string{
	"Connection",
	"Keep-Alive",
	"Proxy-Authenticate",
	"Proxy-Authorization",
	"Te", // canonicalized version of "TE"
	"Trailers",
	"Transfer-Encoding",
	"Upgrade",
}

func copyHeaders(src, dst http.Header) {
	for k, srcVals := range src {
		if slices.Contains(hopHeaders, k) {
			continue
		}
		for _, val := range srcVals {
			dst.Add(k, val)
		}
	}
}

type tableNameOnly struct{ TableName *string }

func (a *API) proxy(rc requestContext, r *http.Request) {
	var input tableNameOnly
	if err := json.Unmarshal(rc.b, &input); err != nil {
		a.replyError(rc, merr.ErrDecodeInput{As: rc.op, Err: err})
		return
	}

	tbl := a.getTable(&rc, nilstr(input.TableName), false, metrics.ReqGetOne)
	if tbl == nil {
		return
	}

	allowed := false
	switch tbl.mode {
	case config.MODE_0_DDB, config.MODE_1_BACKFILL:
		allowed = true // allow all
	case config.MODE_2_SYNC, config.MODE_3_PRE_SQL:
		allowed = slices.Contains(safeToProxy, rc.op)
	}
	if !allowed {
		a.replyError(rc, merr.ErrNotImplemented{})
		return
	}

	// client --> mlrd
	fwd, _ := http.NewRequest("POST", tbl.ddbClient.URL, bytes.NewReader(rc.b))
	copyHeaders(r.Header, fwd.Header)

	//            mlrd <-> DDB
	resp, err := ProxyClient.Do(fwd)
	if err != nil {
		a.replyError(rc, merr.ErrProxy{err})
		return
	}
	defer resp.Body.Close()

	// client <-- mlrd
	copyHeaders(resp.Header, rc.w.Header())
	rc.w.WriteHeader(resp.StatusCode)
	io.Copy(rc.w, resp.Body)
}

// These requests are safe to proxy during migration modes 2 and 3 because
// the don't modify the table or affect data. In modes 4 and 5 when the SQL
// store is authoritative, they don't proxy (HTTP 501) because they're no
// longer meaningful. The list does not include handled data and control
// requests like GetItem, PutItem, ListTables, DescribeTable, and so forth.
// For example, BatchExecuteStatement will proxy in modes 0 and 1, but not
// after becuase mlrd doesn't support PartiQL.
var safeToProxy = []string{
	"DescribeBackup",
	"DescribeContinuousBackups",
	"DescribeContributorInsights",
	"DescribeEndpoints",
	"DescribeExport",
	"DescribeGlobalTable",
	"DescribeGlobalTableSettings",
	"DescribeImport",
	"DescribeKinesisStreamingDestination",
	"DescribeLimits",
	"DescribeTableReplicaAutoScaling",
	"ExportTableToPointInTime",
	"GetResourcePolicy",
	"ListBackups",
	"ListContributorInsights",
	"ListExports",
	"ListGlobalTables",
	"ListImports",
	"ListTagsOfResource",
	"TagResource",
	"UntagResource",
	"UpdateContinuousBackups",
	"UpdateContributorInsights",
}
