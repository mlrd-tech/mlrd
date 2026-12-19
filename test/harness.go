// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package test

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/go-test/deep"

	"github.com/mlrd-tech/mlrd/api"
	"github.com/mlrd-tech/mlrd/config"
	"github.com/mlrd-tech/mlrd/db"
	"github.com/mlrd-tech/mlrd/ddb"
	merr "github.com/mlrd-tech/mlrd/errors"
	"github.com/mlrd-tech/mlrd/ff"
	"github.com/mlrd-tech/mlrd/limit"
	"github.com/mlrd-tech/mlrd/migration"
	"github.com/mlrd-tech/mlrd/mlog"
	"github.com/mlrd-tech/mlrd/mysql"
)

type Harness struct {
	Test      T
	Mode      byte
	DataStore string
	StoreTest bool
	SysConfig string
	Debug     bool
	Configure func(Dataset, string, *config.Table)
	// --
	testNo      int32
	datasets    map[string]Dataset  // Dataset.TableName => Dataset
	testTable   map[string]string   // Dataset.TableName => TableName_testNo
	tbl         map[string]db.Table // testTable => db.Table (quoted db.table name)
	ddbTableDef map[string]*dynamodb.CreateTableInput
	cfgs        map[string]*config.Table
	sqlDDL      db.DDL
	sqlStore    map[string]db.DataStore
	mgh         MigrationHarness
	sqlComment  string
	sys         *config.Sys
	API         *api.API
	ddbl        *dynamodb.Client
	mlrd        *dynamodb.Client
	DB          *sql.DB
	// --
	haveDDB bool
	haveSQL bool
	// --
	result     map[string][]ddb.Item
	lastKey    ddb.Item
	count      int32
	scanned    int32
	errHandler func(err error)
}

func (h *Harness) Run(s any) {
	t := reflect.TypeOf(s)
	sval := reflect.ValueOf(s)
	hval := reflect.ValueOf(h)
	for method := range t.Methods() {
		ret := method.Func.Call([]reflect.Value{sval, hval})
		h.Test.Run(ret[0].String(), ret[1].Interface().(F))
	}
}

func (h *Harness) Init(datasets ...Dataset) {
	if h.testNo != 0 {
		panic("Harness.Init called twice")
	}

	h.Test.Helper()

	h.testNo = atomic.AddInt32(&testCounter, 1)
	h.testTable = map[string]string{}
	h.tbl = map[string]db.Table{}
	h.cfgs = map[string]*config.Table{}
	h.result = map[string][]ddb.Item{}
	h.datasets = map[string]Dataset{}
	h.ddbTableDef = map[string]*dynamodb.CreateTableInput{}
	h.sqlStore = map[string]db.DataStore{}
	h.haveDDB = h.Mode < config.MODE_5_SQL && !h.StoreTest
	h.haveSQL = h.Mode > config.MODE_0_DDB || h.StoreTest

	if h.StoreTest && h.Mode == 0 {
		h.Mode = config.MODE_5_SQL
	}

	// Create mlrd_test and set c.db
	if err := h.setupMySQL(); err != nil {
		h.Test.Fatalf("MySQL error: %s", err)
	}

	// Init sys config and enable debug logging if set
	h.sys = SysConfig // test default
	if h.SysConfig != "" {
		sys, err := config.LoadSystem(h.SysConfig)
		if err != nil {
			h.Test.Fatal(err)
		}
		h.sys = sys
	}
	if h.Debug {
		mlog.Init(h.sys.Log, h.Debug)
	}

	h.ddbl = Client(ddblEndpoint)
	h.mlrd = Client(mlrdEndpoint)

	if h.StoreTest {
		h.sqlDDL = mysql.NewDDL(SysConfig.TableAdmin.SQL.DDL)
		if err := h.sqlDDL.Init(h.Test.Context()); err != nil {
			h.Test.Fatalf("ddl.Init: %s", err)
		}
	} else {
		api := api.NewAPI(context.Background(), h.sys, h.cfgs)
		doneChan, err := api.Start(false)
		if err != nil {
			h.Test.Fatalf("API.Start: %s", err)
		}
		// Make sure http.Server.ListenAndServe doesn't error out immediately
		select {
		case reason := <-doneChan:
			h.Test.Fatalf("API failed to start: %s", reason)
		case <-time.After(20 * time.Millisecond):
		}
		h.API = api
	}

	h.Test.Cleanup(h.Cleanup)

	if MGF != nil && h.Mode > config.MODE_0_DDB && h.Mode < config.MODE_5_SQL {
		h.mgh = MGF.Make(h)
	}

	for _, ds := range datasets {
		testTable, cfg, err := h.initDataset(ds)
		if err != nil {
			if err == ErrTableAlreadySetup {
				continue
			}
			h.Test.Fatal(err)
		}
		if err := h.createTable(testTable, cfg); err != nil {
			h.Test.Fatal(err)
		}

		if h.mgh != nil {
			if err := h.mgh.InitTable(testTable, h.Mode, cfg); err != nil {
				h.Test.Fatal(err)
			}
		}
	}
}

func (h *Harness) Load(ds Dataset, ddb, sql bool) {
	if !h.StoreTest && h.API == nil {
		panic("Harness.Init not called")
	}

	switch h.Mode {
	case config.MODE_0_DDB:
		sql = false
	case config.MODE_5_SQL:
		ddb = false
	}

	haveTable := false
	testTable, cfg, err := h.initDataset(ds)
	if err != nil {
		if err == ErrTableAlreadySetup {
			haveTable = true
		} else {
			h.Test.Fatal(err)
		}
	}
	if !haveTable {
		if err := h.createTable(testTable, cfg); err != nil {
			h.Test.Fatal(err)
		}
	}

	if h.haveDDB {
		_, err := h.ddbl.DeleteTable(h.Test.Context(), &dynamodb.DeleteTableInput{
			TableName: aws.String(testTable),
		})
		if err != nil {
			h.Test.Fatalf("DeleteTable: %v", err)
		}
		_, err = h.ddbl.CreateTable(h.Test.Context(), h.ddbTableDef[testTable])
		if err != nil {
			h.Test.Fatalf("creating table %s: %v", testTable, err)
		}

		if ddb {
			cnt := len(ds.Rows)
			first := 0
			last := min(25, cnt)
			for first < cnt {
				write := h.makeBatchWrite(ds.TableName, ds.Rows[first:last], nil)
				// Write directly to DDB, not via API
				_, err := h.ddbl.BatchWriteItem(h.Test.Context(), write)
				if err != nil {
					h.Test.Fatal(err)
				}
				first = last
				last += 25
				if last > cnt {
					last = cnt
				}
			}
		}
	}

	if h.haveSQL {
		_, err := h.DB.ExecContext(h.Test.Context(), "TRUNCATE TABLE "+testTable+h.sqlComment)
		if err != nil {
			h.Test.Fatalf("TRUNCATE TABLE: %v", err)
		}

		if sql {
			if err := h.loadSQL(ds, testTable, ds.SkAttrib != ""); err != nil {
				h.Test.Fatal(err)
			}
		}
	}
}

var ErrTableAlreadySetup = errors.New("table already setup")

func (h *Harness) initDataset(ds Dataset) (string, *config.Table, error) {
	if _, ok := h.datasets[ds.TableName]; ok {
		testTable := h.testTable[ds.TableName]
		cfg := h.cfgs[testTable]
		return testTable, cfg, ErrTableAlreadySetup
	}
	h.datasets[ds.TableName] = ds

	// Map table name used by dataset and client (Albums) to test table
	// used by mlrd and created in DDB and SQL (Albums_1). Later, this
	// will allow parallel tests. It also helps ensure test table data
	// doesn't get mixed up.
	tableName := ds.TableName                              // Albums
	testTable := fmt.Sprintf("%s_%d", tableName, h.testNo) // Albums_1
	h.testTable[tableName] = testTable                     // Albums -> Albums_1

	loaded, err := config.LoadTables(h.sys, []string{ds.Config}, false) // false = don't finalize yet
	if err != nil {
		h.Test.Fatal(err)
	}
	cfg := loaded[tableName]
	if cfg == nil {
		return "", nil, fmt.Errorf("table %s not loaded (no config)", tableName)
	}

	// Rename table throughout table config
	// Albums -> Albums_1
	cfg.DDB.TableName = testTable
	cfg.Mode = h.Mode

	// Set or remove migration config
	if h.Mode > config.MODE_0_DDB && h.Mode < config.MODE_5_SQL {
		if cfg.Migration == nil {
			cfg.Migration = &migration.Config{}
		}
		cfg.Migration.Step = config.ModeName[h.Mode]
		cfg.Migration.StepNo = h.Mode
	} else {
		cfg.Migration = nil
	}

	if h.haveSQL {
		mysqlNode := MySQLNode(testTable)
		cfg.SQL = &db.Config{Node: mysqlNode}
	} else {
		cfg.SQL = nil
	}

	if h.Configure != nil {
		h.Configure(ds, testTable, cfg)
	}

	cfg.Flags = []string{ff.SAFE_PASSWORD}

	if err := cfg.Finalize(h.sys); err != nil {
		return "", nil, err
	}
	h.cfgs[testTable] = cfg // save after finalize

	priCols, _ := cfg.DDB.PrimaryKeyColumns()
	h.tbl[testTable] = db.Table{
		DDB:     testTable,
		Name:    fmt.Sprintf("`%s`.`%s`", MYSQL_DB, testTable),
		PriCols: priCols,
		Pk:      db.KeyColumn{Name: "pk", Code: ds.PkCode},
		Sk:      db.KeyColumn{Name: "sk", Code: ds.SkCode},
	}

	return testTable, cfg, nil
}

func (h *Harness) TableConfig(tableName string) *config.Table {
	testTable := h.testTable[tableName]
	return h.cfgs[testTable]
}

func (h *Harness) Store(tableName string) db.DataStore {
	testTable := h.testTable[tableName]
	s, ok := h.sqlStore[testTable]
	if !ok {
		h.Test.Fatalf("no SQL store for table %s (%s): cfgs=%+v, stores=%+v", tableName, testTable, h.testTable, h.sqlStore)
	}
	return s
}

func (h *Harness) SQLDDL() db.DDL {
	return h.sqlDDL
}

func (h *Harness) dataset(tableName string) Dataset {
	for _, ds := range h.datasets {
		if ds.TableName == tableName {
			return ds
		}
	}
	panic(fmt.Sprintf("no dataset with table name %s", tableName))
}

func (h *Harness) OK(v any, err error) {
	h.Test.Helper()
	h.Nil(err, v)
}

func (h *Harness) WriteReturns(out *ddb.WriteItemOutput, err error, ret ddb.Item) {
	h.Test.Helper()
	h.Nil(err, nil)
	h.Equal(out.Attributes, ret)
}

func (h *Harness) Nil(err error, v ...any) {
	h.Test.Helper()
	if err != nil {
		h.Test.Fatalf("non-nil err: %v", err)
	}
	for i := range v {
		if v[i] != nil && !reflect.ValueOf(v[i]).IsNil() {
			h.Test.Errorf("non-nil retval: %+v", v[i])
		}
	}
}

func (h *Harness) DDB() (mlrd *dynamodb.Client, ddbl *dynamodb.Client) {
	return h.mlrd, h.ddbl
}

func (h *Harness) Cleanup() {
	// The *testing.T context has already been cancelled by Go:
	// "Context returns a context that is canceled just before Cleanup-registered functions are called."
	// So do not use h.Test.Context() here.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if h.API != nil {
		if err := h.API.Stop(ctx, "test.Harness.Cleanup"); err != nil {
			h.Test.Errorf("API.Stop: %v", err)
		}
	}

	if slices.Contains(os.Args, "nocleanup") {
		fmt.Println("# not dropping tables, run test/drop-tables.sh to clean up")
		return
	}

	// Drop tables. Do not use h.Nil (t.Fatalf -> runtime.Goexit) here:
	// Cleanup runs while a test panic is unwinding, and Goexit would abort
	// the panic, swallowing it. Only Errorf in cleanup.
	for _, testTable := range h.testTable {
		if h.haveDDB {
			_, err := h.ddbl.DeleteTable(ctx, &dynamodb.DeleteTableInput{TableName: aws.String(testTable)})
			if err != nil {
				h.Test.Errorf("DeleteTable %s: %v", testTable, err)
			}
		}
		if h.haveSQL {
			tbl := h.tbl[testTable]
			if err := h.DropTable(tbl.Name); err != nil {
				h.Test.Errorf("%v", err)
			}
		}
	}

	h.DB.Close()
}

func (h *Harness) DropTable(testTable string) error {
	_, err := h.DB.ExecContext(context.Background(), "DROP TABLE IF EXISTS "+testTable+h.sqlComment)
	if err != nil {
		return fmt.Errorf("DROP TABLE %s: %v", testTable, err)
	}
	return nil
}

func (h *Harness) createTable(testTable string, tc *config.Table) error {
	if h.StoreTest {
		if _, ok := h.sqlStore[testTable]; ok {
			return nil
		}
		tc := h.cfgs[testTable]
		if tc == nil {
			return fmt.Errorf("setupStore: no table config for %s", testTable)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		mycnf := &db.Config{
			Node: MySQLNode(testTable),
		}
		if err := mycnf.Finalize(testTable, ff.Set{}); err != nil {
			return err
		}
		s := mysql.NewStore(mycnf, tc.DDB, limit.Set{}, Metrics)
		if err := s.Init(ctx, h.sqlDDL); err != nil {
			return err
		}
		h.sqlStore[testTable] = s
		return nil
	}

	// Create table, which is test-numbered so shouldn't exist
	input, err := TableDef(testTable, tc, h.Mode, tc.Migration)
	if err != nil {
		return err
	}
	_, err = h.mlrd.CreateTable(h.Test.Context(), input)
	if err != nil {
		return err
	}
	h.ddbTableDef[testTable] = input

	return nil
}

func (h *Harness) setupMySQL() error {
	cfg := MySQLNode("")
	cfg.Finalize("", ff.Set{})
	dbc, err := db.ConnectAux(cfg, "")
	if err != nil {
		return fmt.Errorf("setupMySQL: sql.Open: %w", err)
	}
	comment := fmt.Sprintf(" /*%s %d*/ ", h.Test.Name(), h.testNo)
	h.sqlComment = comment

	conn, err := dbc.Conn(h.Test.Context())
	if err != nil {
		return fmt.Errorf("setupMySQL: db.Conn: %w", err)
	}
	if _, err := conn.ExecContext(h.Test.Context(), "CREATE DATABASE IF NOT EXISTS "+MYSQL_DB+comment); err != nil {
		return err
	}
	conn.Close()
	dbc.Close()

	// Re-create sql.DB with default db now that ^ has ensured it exists.
	// Necessary otherwise new conn won't default to the correct test db.
	cfg.Db = MYSQL_DB
	dbc, err = db.ConnectAux(cfg, "")
	if err != nil {
		return fmt.Errorf("setupMySQL: sql.Open: %w", err)
	}
	h.DB = dbc

	return nil
}

func (h *Harness) loadSQL(ds Dataset, testTable string, withSk bool) error {
	tx, err := h.DB.Begin()
	if err != nil {
		return err
	}
	cols := "(pk, sk, item)"
	vals := "(?, ?, ?)"
	if !withSk {
		cols = "(pk, item)"
		vals = "(?, ?)"
	}

	q := "INSERT INTO " + MYSQL_DB + "." + testTable + cols + " VALUES " + vals + " AS new ON DUPLICATE KEY UPDATE item = new.item" + h.sqlComment
	for _, row := range ds.Rows {
		item, err := json.Marshal(row.Item)
		if err != nil {
			tx.Rollback()
			return fmt.Errorf("cannot marshal row %+v: %v", row, err)
		}
		if withSk {
			var pk, sk any
			if ds.PkCode != ddb.B {
				pk = row.Pk
			} else {
				pk = B(row.Pk)
			}
			if ds.SkCode != ddb.B {
				sk = row.Sk
			} else {
				sk = B(row.Sk)
			}
			_, err = tx.Exec(q, pk, sk, string(item))
		} else {
			var pk any
			if ds.PkCode != ddb.B {
				pk = row.Pk
			} else {
				pk = B(row.Pk)
			}
			_, err = tx.Exec(q, pk, string(item))
		}
		if err != nil {
			tx.Rollback()
			return fmt.Errorf("INSERT: %v", err)
		}
	}
	return tx.Commit()
}

func (h *Harness) Read(tableName string, ddbRow, sqlRow Row) (ddbItem, sqlItem ddb.Item, err error) {
	h.Test.Helper()
	ds := h.dataset(tableName)
	testTable := h.testTable[tableName]

	if ddbRow.Pk != "" {
		input := &dynamodb.GetItemInput{
			TableName: aws.String(testTable),
			Key:       ds.Key(ddbRow).AV(),
		}
		var output *dynamodb.GetItemOutput
		output, err = h.ddbl.GetItem(h.Test.Context(), input)
		if output != nil && output.Item != nil {
			ddbItem = ddb.NewItem(output.Item)
			if len(ddbItem) != 0 {
				ddbItem["_d"] = ddb.Value{ddb.BOOL, false}
			}
		}
	}

	if sqlRow.Pk != "" {
		dCol := "item, IFNULL(d, 0)"
		var j json.RawMessage
		var d byte
		if sqlRow.Sk != "" {
			err = h.DB.QueryRow("SELECT "+dCol+" FROM "+testTable+" WHERE pk=? AND sk=?"+h.sqlComment, sqlRow.Pk, sqlRow.Sk).Scan(&j, &d)
		} else {
			err = h.DB.QueryRow("SELECT "+dCol+" FROM "+testTable+" WHERE pk=?"+h.sqlComment, sqlRow.Pk).Scan(&j, &d)
		}
		if err != nil {
			if err == sql.ErrNoRows {
				err = nil
			}
			return
		}
		sqlItem = ddb.Item{}
		if err := json.Unmarshal(j, &sqlItem); err != nil {
			h.Test.Fatalf("json.Unmarshal: %v", err)
		}
		sqlItem["_d"] = ddb.Value{ddb.BOOL, d == 1}
	}

	return
}

func (h *Harness) GetItem(tableName string, row Row, opts ...OpOpt) {
	h.Test.Helper()
	ds := h.dataset(tableName)
	testTable := h.testTable[tableName]
	input := &dynamodb.GetItemInput{
		TableName: aws.String(testTable),
		Key:       ds.Key(row).AV(),
	}
	for _, op := range opts {
		op(input)
	}
	h.result[testTable] = nil
	output, err := h.mlrd.GetItem(h.Test.Context(), input)
	h.errorHandler(err, false)
	if output != nil && len(output.Item) > 0 {
		item := ddb.NewItem(output.Item)
		h.result[testTable] = []ddb.Item{item}
	}
}

func (h *Harness) BatchGet(tableName string, rows []Row, opts ...OpOpt) {
	h.Test.Helper()
	ds := h.dataset(tableName)
	testTable := h.testTable[tableName]

	keys := make([]map[string]types.AttributeValue, len(rows))
	for i, row := range rows {
		keys[i] = ds.Key(row).AV()
	}

	input := &dynamodb.BatchGetItemInput{
		RequestItems: map[string]types.KeysAndAttributes{
			testTable: {Keys: keys},
		},
	}
	for _, op := range opts {
		op(input)
	}

	h.result[testTable] = nil

	output, err := h.mlrd.BatchGetItem(h.Test.Context(), input)
	h.errorHandler(err, false)

	if output != nil {
		for testTable, resp := range output.Responses {
			items := make([]ddb.Item, len(resp))
			for i := range resp {
				items[i] = ddb.NewItem(resp[i])
			}
			h.result[testTable] = items
		}
	}
}

func (h *Harness) Query(tableName string, keyCond string, opts ...OpOpt) {
	h.Test.Helper()
	testTable := h.testTable[tableName]

	input := &dynamodb.QueryInput{
		TableName:              aws.String(testTable),
		KeyConditionExpression: aws.String(keyCond),
	}
	for _, op := range opts {
		op(input)
	}

	h.result[testTable] = nil
	h.lastKey = nil

	output, err := h.mlrd.Query(h.Test.Context(), input)
	h.errorHandler(err, false)

	if output != nil {
		items := make([]ddb.Item, len(output.Items))
		for i := range output.Items {
			items[i] = ddb.NewItem(output.Items[i])
		}
		h.result[testTable] = items
		h.lastKey = ddb.NewItem(output.LastEvaluatedKey)
	}
}

func (h *Harness) Scan(tableName string, opts ...OpOpt) {
	h.Test.Helper()
	testTable := h.testTable[tableName]

	input := &dynamodb.ScanInput{
		TableName: aws.String(testTable),
	}
	for _, op := range opts {
		op(input)
	}

	h.result[testTable] = nil
	h.lastKey = nil
	h.count = 0
	h.scanned = 0

	output, err := h.mlrd.Scan(h.Test.Context(), input)
	h.errorHandler(err, false)

	if output != nil {
		h.count = output.Count
		h.scanned = output.ScannedCount
		h.lastKey = ddb.NewItem(output.LastEvaluatedKey)
		items := make([]ddb.Item, len(output.Items))
		for i := range output.Items {
			items[i] = ddb.NewItem(output.Items[i])
		}
		h.result[testTable] = items
	}
}

func (h *Harness) PutItem(tableName string, row Row, opts ...OpOpt) {
	h.Test.Helper()
	testTable := h.testTable[tableName]
	input := &dynamodb.PutItemInput{
		TableName: aws.String(testTable),
		Item:      row.Item.AV(),
	}
	for _, op := range opts {
		op(input)
	}
	output, err := h.mlrd.PutItem(h.Test.Context(), input)
	h.errorHandler(err, false)
	if output == nil || output.Attributes == nil {
		h.result[testTable] = nil
	} else {
		item := ddb.NewItem(output.Attributes)
		h.result[testTable] = []ddb.Item{item}
	}
}

func (h *Harness) UpdateItem(tableName string, row Row, updateExpr string, aliases map[string]string, values map[string]types.AttributeValue, opts ...OpOpt) {
	h.Test.Helper()
	ds := h.dataset(tableName)
	testTable := h.testTable[tableName]
	input := &dynamodb.UpdateItemInput{
		TableName:                 aws.String(testTable),
		Key:                       ds.Key(row).AV(),
		UpdateExpression:          aws.String(updateExpr),
		ExpressionAttributeNames:  aliases,
		ExpressionAttributeValues: values,
	}
	for _, op := range opts {
		op(input)
	}
	output, err := h.mlrd.UpdateItem(h.Test.Context(), input)
	h.errorHandler(err, false)
	if output == nil || output.Attributes == nil {
		h.result[testTable] = nil
	} else {
		item := ddb.NewItem(output.Attributes)
		h.result[testTable] = []ddb.Item{item}
	}
}

func (h *Harness) DeleteItem(tableName string, row Row, opts ...OpOpt) error {
	h.Test.Helper()
	ds := h.dataset(tableName)
	testTable := h.testTable[tableName]
	input := &dynamodb.DeleteItemInput{
		TableName: aws.String(testTable),
		Key:       ds.Key(row).AV(),
	}
	for _, op := range opts {
		op(input)
	}
	output, err := h.mlrd.DeleteItem(h.Test.Context(), input)
	h.errorHandler(err, false)
	if output == nil || output.Attributes == nil {
		h.result[testTable] = nil
	} else {
		item := ddb.NewItem(output.Attributes)
		h.result[testTable] = []ddb.Item{item}
	}
	return nil
}

func (h *Harness) BatchWrite(tableName string, put, del []Row, opts ...OpOpt) {
	input := h.makeBatchWrite(tableName, put, del)
	for _, op := range opts {
		op(input)
	}
	output, err := h.mlrd.BatchWriteItem(h.Test.Context(), input)
	h.errorHandler(err, false)
	if output != nil && output.UnprocessedItems != nil {
		for tableName, items := range output.UnprocessedItems {
			h.Test.Errorf("table %s, %d unprocessed items, expected 0: %+v", tableName, len(output.UnprocessedItems), items)
		}
	}
}

func (h *Harness) makeBatchWrite(tableName string, put, del []Row) *dynamodb.BatchWriteItemInput {
	h.Test.Helper()
	ds := h.dataset(tableName)
	testTable := h.testTable[tableName]
	writes := make([]types.WriteRequest, 0, len(put)+len(del))
	for _, row := range put {
		writes = append(writes, types.WriteRequest{
			PutRequest: &types.PutRequest{Item: row.Item.AV()},
		})
	}
	for _, row := range del {
		writes = append(writes, types.WriteRequest{
			DeleteRequest: &types.DeleteRequest{Key: ds.Key(row).AV()},
		})
	}
	return &dynamodb.BatchWriteItemInput{
		RequestItems: map[string][]types.WriteRequest{
			testTable: writes,
		},
	}
}

func (h *Harness) AssertResult(tableName string, rows ...Row) {
	h.Test.Helper()
	testTable := h.testTable[tableName]
	ds := h.dataset(tableName)

	// Have to compare Item, not Row, because a projection might
	// remove pk/sk attributes

	got := make([]Row, len(h.result[testTable]))
	pk := ds.PkAttrib
	sk := ds.SkAttrib
	if len(got) == 0 {
		if rows == nil {
			rows = []Row{} // make deep.Equal work because nil != []Row{}
		}
		goto diff
	}

	if _, ok := h.result[testTable][0][pk]; !ok {
		// Need to find another partition key
		for _, alt := range ds.AltSort {
			if _, ok = h.result[testTable][0][alt]; ok {
				pk = alt
				break
			}
		}
		if !ok {
			err := fmt.Sprintf("result doesn't have pk, sk, or alternate sort attrib: %+v", h.result[testTable][0])
			panic(err)
		}
	}
	if sk != "" {
		if _, ok := h.result[testTable][0][sk]; !ok {
			for _, alt := range ds.AltSort {
				if _, ok = h.result[testTable][0][alt]; ok {
					sk = alt
					break
				}
			}
			if !ok {
				err := fmt.Sprintf("result doesn't have pk, sk, or alternate sort attrib: %+v", h.result[testTable][0])
				panic(err)
			}
		}
	}

	for i, item := range h.result[testTable] {
		var val string
		if ds.PkCode == ddb.B {
			val = base64.StdEncoding.EncodeToString(item[pk].Data.([]byte))
		} else {
			val = item[pk].Data.(string)
		}
		got[i] = Row{
			Pk:   val,
			Item: item,
		}
		if sk != "" {
			if ds.PkCode == ddb.B {
				val = base64.StdEncoding.EncodeToString(item[sk].Data.([]byte))
			} else {
				val = item[sk].Data.(string)
			}
			got[i].Sk = val
		}
	}
	RowSet(got).Sort()
	RowSet(rows).Sort() // expected

diff:
	diff := deep.Equal(got, rows)
	if diff != nil {
		h.Test.Log("got:", dump(got))
		h.Test.Errorf("result: %+v", diff)
	}
}

func (h *Harness) AssertScan(tableName string, lastKey ddb.Item, count, scanned int32) {
	h.Test.Helper()
	diff := deep.Equal(h.lastKey, lastKey)
	if diff != nil {
		h.Test.Log(dump(h.lastKey))
		h.Test.Errorf("last key: %s", diff)
	}
	if h.count != count {
		h.Test.Errorf("count %d != %d", h.count, count)
	}
	if h.scanned != scanned {
		h.Test.Errorf("scanned %d != %d", h.scanned, scanned)
	}
}

func (h *Harness) AssertTables(tableName string, ddbRows []Row, sqlRows []Row) {
	h.Test.Helper()
	ds := h.dataset(tableName)
	pk := ds.PkAttrib
	sk := ds.SkAttrib
	testTable := h.testTable[tableName]

	var got []Row
	var diff1, diff2 []string
	var input dynamodb.ScanInput
	var out *dynamodb.ScanOutput
	var err error

	// ----------------------------------------------------------------------
	// DDB

	if h.haveDDB {
		input = dynamodb.ScanInput{
			TableName: aws.String(testTable),
		}
		out, err = h.ddbl.Scan(h.Test.Context(), &input)
		if err != nil {
			h.Test.Fatalf("Scan: %v", err)
		}
		got = make([]Row, len(out.Items))
		for i := range out.Items {
			got[i].Item = ddb.NewItem(out.Items[i])
			got[i].Pk = got[i].Item[pk].Data.(string)
			if sk != "" {
				got[i].Sk = got[i].Item[sk].Data.(string)
			}

			// SS, NS, and BS are not sorted and order is not preserved:
			//   The order of the values within a set is not preserved.
			//   Therefore, your applications must not rely on any particular
			//   order of elements within the set.
			// But for testing consistency, sort them.
			// for _, vt := range got[i].Item {
			// 	switch vt.Code {
			// 	case ddb.SS, ddb.NS, ddb.BS:
			// 		sort.Strings(vt.Data.([]string))
			// 	}
			// }
		}

		// Expected rows are not ordered
		// Scan results are unordered, so sort rows for test reliability
		RowSet(got).Sort()
		RowSet(ddbRows).Sort()

		diff1 = deep.Equal(got, ddbRows)
		if diff1 != nil {
			h.Test.Log("DDB got:", dump(got))
			h.Test.Fatalf("DDB rows: %s", diff1)
		}
	}

	// ----------------------------------------------------------------------
	// SQL

	if h.haveSQL {
		var q string
		if sk != "" {
			q = "SELECT pk, sk, item FROM " + testTable + " WHERE d IS NULL ORDER BY pk, sk" + h.sqlComment
		} else {
			q = "SELECT pk, '', item FROM " + testTable + " WHERE d IS NULL ORDER BY pk" + h.sqlComment
		}
		rows, err := h.DB.QueryContext(h.Test.Context(), q)
		if err != nil {
			h.Test.Fatalf("QueryContext: %v", err)
		}
		defer rows.Close()
		got = []Row{}
		for rows.Next() {
			row := Row{}
			var bytes json.RawMessage
			pkVal := SorN{Code: ds.PkCode}
			skVal := SorN{Code: ds.SkCode}
			if err := rows.Scan(&pkVal, &skVal, &bytes); err != nil {
				h.Test.Fatalf("rows.Scan: %v", err)
			}
			if err := json.Unmarshal(bytes, &row.Item); err != nil {
				h.Test.Fatalf("json.Unmarshal: %v", err)
			}
			row.Pk = pkVal.String
			row.Sk = skVal.String
			got = append(got, row)
		}

		// Expected rows are unordered, but gotten rows ^ are ORDER BY pk, sk
		RowSet(sqlRows).Sort()

		diff2 = deep.Equal(got, sqlRows)
		if diff2 != nil {
			h.Test.Log("SQL got:", dump(got))
			h.Test.Fatalf("SQL rows: %v", diff2)
		}
	}
}

func (h *Harness) Equal(got, expect any) {
	h.Test.Helper()
	if diff := deep.Equal(got, expect); diff != nil {
		h.Test.Log(dump(got))
		h.Test.Error(diff)
	}
}

func (h *Harness) Result(tableName string) []ddb.Item {
	testTable := h.testTable[tableName]
	return h.result[testTable]
}

// LastKey returns LastEvaluatedKey from the last Query or Scan, or nil if
// there are no more pages.
func (h *Harness) LastKey() ddb.Item {
	return h.lastKey
}

func dump(v any) string {
	bytes, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Sprintf("ERROR: %s\n%+v", err, v)
	}
	return string(bytes)
}

func (h *Harness) MatchesN(n int, items []ddb.Item, err error) {
	h.Test.Helper()
	if err != nil {
		h.Test.Error(err)
	}
	if len(items) != n {
		h.Test.Errorf("got %d rows, expected %d: %+v", len(items), n, items)
	}
}

func (h *Harness) CondFail(out *ddb.WriteItemOutput, err error) {
	h.Test.Helper()
	h.condFail(out, err, nil)
}

func (h *Harness) CondFailWithCCF(out *ddb.WriteItemOutput, err error, failed ddb.Item) {
	h.Test.Helper()
	h.condFail(out, err, failed)
}

func (h *Harness) condFail(out *ddb.WriteItemOutput, err error, failed ddb.Item) {
	h.Test.Helper()

	var condFails merr.ErrConditionFails
	if err == nil {
		h.Test.Errorf("no error, expected ErrConditionFails")
	} else {
		if !errors.As(err, &condFails) {
			h.Test.Fatalf("got error %T, expected ErrConditionFails", err)
		}
	}

	if out != nil {
		h.Test.Errorf("got WriteItemOutput, expected nil on cond fail: %+v", out)
	}

	if failed != nil { // return value on CCF
		if condFails.Item == nil {
			h.Test.Errorf("no ConditionFails.Item, expected failed item")
		} else {
			if diff := deep.Equal(condFails.Item, failed); diff != nil {
				h.Test.Errorf("failed item: %+v", diff)
			}
		}
	}
}

func (h *Harness) errorHandler(err error, fatal bool) {
	h.Test.Helper()
	if h.errHandler != nil {
		h.errHandler(err)
		h.errHandler = nil
		return
	}
	if err == nil {
		return
	}
	if fatal {
		h.Test.Fatal(err)
		return
	}
	h.Test.Error(err)
}

func (h *Harness) ReturnsError(f func(err error)) {
	h.errHandler = f
}

func (h *Harness) ClientError(err error) {
	h.Test.Helper()
	if err == nil {
		h.Test.Errorf("no client error, expected HTTP 400")
		return
	}
	var statusCode int
	if e, ok := errors.AsType[*awshttp.ResponseError](err); ok {
		statusCode = e.Response.StatusCode
	}
	if statusCode != 400 {
		h.Test.Errorf("got HTTP %d, expected 400", statusCode)
	}
}

func (h *Harness) ClientConditionFails(err error) {
	h.Test.Helper()
	h.asCondFail(err)
}

func (h *Harness) ClientConditionFailsWithItem(item ddb.Item) func(err error) {
	return func(err error) {
		h.Test.Helper()
		condFail, ok := h.asCondFail(err)
		if ok {
			gotItem := ddb.NewItem(condFail.Item)
			if diff := deep.Equal(gotItem, item); diff != nil {
				h.Test.Errorf("cond fail item: %v", diff)
			}
		}
	}
}

func (h *Harness) asCondFail(err error) (*types.ConditionalCheckFailedException, bool) {
	h.Test.Helper()
	var c *types.ConditionalCheckFailedException
	if !errors.As(err, &c) {
		h.Test.Errorf("error type %T (%s), expected types.ConditionalCheckFailedException", err, err)
		return c, false
	}
	return c, true
}

func (h *Harness) ErrorHandler(f func(err error)) {
	h.errHandler = f
}

func (h *Harness) TestTable(tableName string) (string, db.Table) {
	if testTable, ok := h.testTable[tableName]; ok {
		return testTable, h.tbl[testTable]
	}
	dbName := MYSQL_DB
	tableName += strconv.Itoa(int(h.testNo))
	return tableName, db.Table{DDB: tableName, Name: fmt.Sprintf("`%s`.`%s`", dbName, tableName)}
}

func (h *Harness) TruncateTable(testTable string) {
	h.Test.Helper()
	_, err := h.DB.ExecContext(h.Test.Context(), "TRUNCATE TABLE "+testTable+h.sqlComment)
	if err != nil {
		h.Test.Fatalf("TRUNCATE TABLE: %v", err)
	}
}
