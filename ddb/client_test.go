// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package ddb_test

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/mlrd-tech/mlrd/aws"
	"github.com/mlrd-tech/mlrd/ddb"
	"github.com/mlrd-tech/mlrd/metrics"
)

// awsAccount returns an account that uses only the given AWS config file
// contents and static credentials, not the real AWS config of the user.
func awsAccount(t *testing.T, cfg string) aws.Account {
	t.Helper()
	file := filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(file, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AWS_CONFIG_FILE", file)
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", filepath.Join(t.TempDir(), "none"))
	t.Setenv("AWS_PROFILE", "")
	t.Setenv("AWS_ENDPOINT_URL", "")
	t.Setenv("AWS_ENDPOINT_URL_DYNAMODB", "")
	t.Setenv("AWS_ACCESS_KEY_ID", "local")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "local")
	return aws.Account{Region: "us-east-1"}
}

// Client.URL is used to proxy requests, so it must be the same endpoint that
// the client uses, including a custom endpoint.
func Test_Client_URL_CustomEndpoint(t *testing.T) { // @AI [dn]
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"Table":{"TableName":"Albums"}}`)) // DescribeTable
	}))
	defer s.Close()
	acct := awsAccount(t, "[default]\nendpoint_url = "+s.URL+"\n")

	tbl := &ddb.Table{TableName: "Albums"}
	c := ddb.NewClient(tbl, metrics.NewRecorder(false, true, &metrics.Config{}, "Albums"))
	if err := c.Init(t.Context(), acct, false); err != nil {
		t.Fatal(err)
	}
	if c.URL != s.URL {
		t.Errorf("Client: got URL %s, expected %s", c.URL, s.URL)
	}

	_, url, err := ddb.NewCtrlClient(t.Context(), acct)
	if err != nil {
		t.Fatal(err)
	}
	if url != s.URL {
		t.Errorf("NewCtrlClient: got URL %s, expected %s", url, s.URL)
	}
}

func Test_NewCtrlClient_DefaultEndpoint(t *testing.T) { // @AI [dn]
	_, url, err := ddb.NewCtrlClient(t.Context(), awsAccount(t, ""))
	if err != nil {
		t.Fatal(err)
	}
	if expect := "https://dynamodb.us-east-1.amazonaws.com"; url != expect {
		t.Errorf("got URL %s, expected %s", url, expect)
	}
}
