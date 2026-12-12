// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"io"
	"net/http"
	"slices"
	"time"

	merr "github.com/mlrd-tech/mlrd/errors"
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

func (a *API) proxy(w http.ResponseWriter, r *http.Request, body io.Reader) {
	// client --> mlrd
	fwd, _ := http.NewRequest("POST", a.proxyURL, body)
	copyHeaders(r.Header, fwd.Header)

	//            mlrd <-> DDB
	resp, err := ProxyClient.Do(fwd)
	if err != nil {
		rc := requestContext{w: w}
		a.replyError(rc, merr.ErrProxy{err})
		return
	}
	defer resp.Body.Close()

	// client <-- mlrd
	copyHeaders(resp.Header, w.Header())
	w.WriteHeader(resp.StatusCode)
	io.Copy(w, resp.Body)
}

var notSupported = []string{
	"BatchExecuteStatement", // PartiQL
	//"BatchGetItem",
	//"BatchWriteItem",
	"CreateBackup",
	"CreateGlobalTable",
	//"CreateTable",
	"DeleteBackup",
	//"DeleteItem",
	"DeleteResourcePolicy",
	//"DeleteTable",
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
	//"DescribeTable",
	"DescribeTableReplicaAutoScaling",
	"DescribeTimeToLive",
	"DisableKinesisStreamingDestination",
	"EnableKinesisStreamingDestination",
	"ExecuteStatement",   // PartiQL
	"ExecuteTransaction", // PartiQL
	"ExportTableToPointInTime",
	//"GetItem",
	"GetResourcePolicy",
	"ImportTable",
	"ListBackups",
	"ListContributorInsights",
	"ListExports",
	"ListGlobalTables",
	"ListImports",
	//"ListTables",
	"ListTagsOfResource",
	//"PutItem",
	"PutResourcePolicy",
	//"Query",
	"RestoreTableFromBackup",
	"RestoreTableToPointInTime",
	//"Scan",
	"TagResource",
	//"TransactGetItems",
	//"TransactWriteItems",
	"UntagResource",
	"UpdateContinuousBackups",
	"UpdateContributorInsights",
	"UpdateGlobalTable",
	"UpdateGlobalTableSettings",
	//"UpdateItem",
	"UpdateKinesisStreamingDestination",
	"UpdateTable",
	"UpdateTableReplicaAutoScaling",
	"UpdateTimeToLive",
}
