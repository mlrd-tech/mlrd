// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"log"
	"path"
	"runtime"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/go-test/deep"

	maws "github.com/mlrd-tech/mlrd/aws"
	"github.com/mlrd-tech/mlrd/config"
	"github.com/mlrd-tech/mlrd/ddb"
	"github.com/mlrd-tech/mlrd/metrics"
	"github.com/mlrd-tech/mlrd/mlog"
)

var (
	testCounter  int32
	ddblEndpoint = "http://127.0.0.1:8000"
	mlrdEndpoint = "http://127.0.0.1:7999"
	Dir          = ""
	SysConfig    *config.Sys
	Metrics      *metrics.Recorder
	EmptyTable   = []Row{}
	Ctx          = context.Background()
	AWS          = maws.Account{Profile: "local"}
)

func init() {
	_, filename, _, _ := runtime.Caller(0)
	Dir = path.Dir(filename)
	log.SetFlags(log.Lshortfile)
	deep.NilSlicesAreEmpty = true

	SysConfig = config.NewSys()
	SysConfig.Metrics = metrics.Default()
	SysConfig.Log = mlog.Config{
		Text:  true,
		Level: "warn",
		Subsys: map[string]string{
			mlog.INIT.String(): "warn",  // too noisy in tests
			mlog.API.String():  "error", // too noisy in tests
			mlog.TEST.String(): "info",
		},
	}
	mysqlNode := MySQLNode("") // table set by Harness
	SysConfig.TableAdmin = &config.TableAdmin{
		AWS: &config.AWSAdmin{
			DDL: maws.Account{Profile: "ddb_local"},
		},
		SQL: &config.SQLAdmin{
			DDL:  mysqlNode,
			Data: mysqlNode,
		},
	}

	if err := SysConfig.Finalize(); err != nil {
		panic(err.Error())
	}
	mlog.Init(SysConfig.Log, false)
	Metrics = metrics.NewRecorder(false, false, &SysConfig.Metrics, "")
}

func Alias(s ...string) map[string]string {
	a := map[string]string{}
	for i := 0; i < len(s); i += 2 {
		a[s[i]] = s[i+1]
	}
	return a
}

type NamedValue struct {
	Name  string
	Value ddb.Value
}

func V(name string, code ddb.Code, data any) NamedValue {
	return NamedValue{
		Name:  name,
		Value: ddb.Value{code, data},
	}
}

func Value(nv ...NamedValue) map[string]types.AttributeValue {
	m := map[string]types.AttributeValue{}
	for i := range nv {
		m[nv[i].Name] = nv[i].Value.AV()
	}
	return m
}

func File(f string) string {
	return path.Join(Dir, f)
}

func List(ls []string) []ddb.Value {
	v := make([]ddb.Value, len(ls))
	for i := range ls {
		v[i] = ddb.Value{ddb.S, ls[i]}
	}
	return v
}

func B(s string) []byte {
	b, _ := base64.StdEncoding.DecodeString(s)
	return b
}

type F = func(*testing.T)

type Case func(*Harness) (string, F)

// Suite contains request integration test cases keyed on mode => request.
var Suite = map[byte][]Case{
	config.MODE_0_DDB:      {},
	config.MODE_1_BACKFILL: {},
	config.MODE_2_SYNC:     {},
	config.MODE_3_PRE_SQL:  {},
	config.MODE_4_SQL:      {},
}

func Name() string {
	pc := make([]uintptr, 1)
	n := runtime.Callers(2, pc)
	if n == 0 {
		return "unknown_test_case"
	}
	name := runtime.FuncForPC(pc[0]).Name()
	i := strings.LastIndex(name, ".")
	return name[i+1:]
}

func Nil(t T, err error, others ...any) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range others {
		if v != nil {
			t.Fatal(v)
		}
	}
}

type T interface {
	Error(args ...any)
	Errorf(format string, args ...any)
	Fatal(args ...any)
	Fatalf(format string, args ...any)
	Helper()
	Log(args ...any)
	Logf(format string, args ...any)
	Name() string
	Context() context.Context
	Run(name string, f func(t *testing.T)) bool
	Cleanup(func())
}

type Log struct{}

var _ T = Log{}

func (l Log) Error(args ...any)                          { log.Println(args...) }
func (l Log) Errorf(format string, args ...any)          { log.Printf(format, args...) }
func (l Log) Fatal(args ...any)                          { log.Fatal(args...) }
func (l Log) Fatalf(format string, args ...any)          { log.Fatalf(format, args...) }
func (l Log) Helper()                                    {}
func (l Log) Log(args ...any)                            { log.Println(args...) }
func (l Log) Logf(format string, args ...any)            { log.Printf(format, args...) }
func (l Log) Name() string                               { return "loader" }
func (l Log) Context() context.Context                   { return context.Background() }
func (l Log) Cleanup(func())                             {}
func (l Log) Run(name string, f func(t *testing.T)) bool { panic("test.Log does not implement Run") }

func Dump(t *testing.T, what string, x any) {
	t.Helper()
	bytes, err := json.MarshalIndent(x, "", "  ")
	if err != nil {
		t.Logf("ERROR: %s\n%+v", err, x)
	} else {
		t.Logf("%s: %s", what, string(bytes))
	}
}
