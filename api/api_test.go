// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/go-test/deep"

	"github.com/mlrd-tech/mlrd/config"
	"github.com/mlrd-tech/mlrd/db"
	"github.com/mlrd-tech/mlrd/ddb"
	"github.com/mlrd-tech/mlrd/test"
	"github.com/mlrd-tech/mlrd/test/dataset"
)

type Suite struct{}

func W(mode byte) (writeDDB, writeSQL bool) {
	// Only mode 5 SQL does not write to DDB; the rest write DDB
	writeDDB = mode < config.MODE_4_SQL
	// Mode 0 (ddb) and 1 (backfill) do not write to SQL, the rest write SQL
	writeSQL = mode > config.MODE_1_BACKFILL
	return
}

// Writes represents writes on DDB, SQL, or both depending on the mode.
// It's a test convenience for multi-mode test cases to avoid littering
// them with if-else statements based on the mode. See uni_UpdateItem as
// an example of usage.
type Writes struct {
	writeDDB bool
	writeSQL bool
	ddbRows  []test.Row // expected in ddb
	sqlRows  []test.Row // expected in sql
}

func NewWrites(ds test.Dataset, mode byte, loadData bool) *Writes {
	rw := &Writes{
		ddbRows: test.EmptyTable,
		sqlRows: test.EmptyTable,
	}
	rw.writeDDB, rw.writeSQL = W(mode)
	if loadData {
		if rw.writeDDB {
			rw.ddbRows = make([]test.Row, len(ds.Rows))
		}
		if rw.writeSQL {
			rw.sqlRows = make([]test.Row, len(ds.Rows))
		}
		for i, r := range ds.Rows {
			c := r.Clone()
			if rw.writeDDB {
				rw.ddbRows[i] = c
			}
			if rw.writeSQL {
				rw.sqlRows[i] = c
			}
		}
	}
	return rw
}

func (rw *Writes) Insert(rows ...test.Row) {
	for _, row := range rows {
		if rw.writeDDB {
			if &rw.ddbRows == &test.EmptyTable {
				rw.ddbRows = make([]test.Row, 0, 11)
			}
			rw.ddbRows = append(rw.ddbRows, row)
		}
		if rw.writeSQL {
			if &rw.sqlRows == &test.EmptyTable {
				rw.sqlRows = make([]test.Row, 0, 11)
			}
			rw.sqlRows = append(rw.sqlRows, row)
		}
	}
}

func (rw *Writes) Update(ur test.Row) {
	if rw.writeDDB {
		for i, r := range rw.ddbRows {
			if r.Pk == ur.Pk && r.Sk == ur.Sk {
				rw.ddbRows[i] = ur
				break
			}
		}
	}
	if rw.writeSQL {
		for i, r := range rw.sqlRows {
			if r.Pk == ur.Pk && r.Sk == ur.Sk {
				rw.sqlRows[i] = ur
				break
			}
		}
	}
}

func (rw *Writes) Delete(ur test.Row) {
	cut := -1
	if rw.writeDDB {
		for i, r := range rw.ddbRows {
			if r.Pk == ur.Pk && r.Sk == ur.Sk {
				cut = i
			}
		}
		if cut > -1 {
			rw.ddbRows = slices.Delete(rw.ddbRows, cut, cut+1)
		}
	}
	if rw.writeSQL {
		cut = -1
		for i, r := range rw.sqlRows {
			if r.Pk == ur.Pk && r.Sk == ur.Sk {
				cut = i
				break
			}
		}
		if cut > -1 {
			rw.sqlRows = slices.Delete(rw.sqlRows, cut, cut+1)
		}
	}
}

// --------------------------------------------------------------------------

func Test_Data_Types(t *testing.T) {
	// DO NOT LOAD DATA. Use Init or Setup(ds, false, false). Half of the test
	// is inserting every data type. The other half is reading it back.
	t.Run("ddb_mode", func(t *testing.T) {
		h := &test.Harness{
			Test: t,
			Mode: config.MODE_0_DDB,
		}
		h.Init(dataset.Complex1) // creates table, doesn't load data

		everyDataType := test.GetRow(dataset.Complex1, "Id", "every-data-type")
		testtable := dataset.Complex1.TableName

		h.PutItem(testtable, everyDataType)
		h.AssertResult(testtable)
		h.AssertTables(
			testtable,
			[]test.Row{everyDataType}, // DDB
			test.EmptyTable,           // SQL
		)

		h.GetItem(testtable, everyDataType)
		h.AssertResult(testtable, everyDataType)
	})

	t.Run("sql_mode", func(t *testing.T) {
		h := &test.Harness{
			Test: t,
			Mode: config.MODE_5_SQL,
		}
		h.Init(dataset.Complex1) // creates table, doesn't load data

		everyDataType := test.GetRow(dataset.Complex1, "Id", "every-data-type")
		testtable := dataset.Complex1.TableName

		h.PutItem(testtable, everyDataType)
		h.AssertResult(testtable)
		h.AssertTables(
			testtable,
			test.EmptyTable,           // DDB
			[]test.Row{everyDataType}, // SQL
		)

		h.GetItem(testtable, everyDataType)
		h.AssertResult(testtable, everyDataType)
	})
}

func Test_Pagination(t *testing.T) {
	// DDB Scan does NOT return items in primary key order because it has
	// N-many partitions. However, mlrd Scan does return items sorted by
	// primary key because it walks the primary key in order. This could
	// change depending on the SQL store.
	h := &test.Harness{
		Test: t,
		Mode: config.MODE_5_SQL,
	}
	h.Init(dataset.Albums1)
	h.Load(dataset.Albums1, false, true)

	albums := dataset.Albums1.TableName
	allAlbums := dataset.Albums1.Rows

	h.Scan(
		albums,
		test.WithNames(test.Alias("#y", "Year")),
		test.WithProjection("#y"),
		test.WithLimit(1),
	)
	firstRow := allAlbums[0]
	h.AssertResult(albums, firstRow.Only("Year", "Year", "Year"))
	h.AssertScan(albums, dataset.Albums1.Key(allAlbums[0]), 1, 1)
}

func Test_Pagination_Index(t *testing.T) { // @AI
	// Paginate (walk) the primary key and secondary indexes for all four
	// combinations of primary key and index with/without a sort key (see
	// db.Index.Walk). Every page size and direction must return every row
	// exactly once in index order: index keys first, then primary key to
	// break ties because secondary index values are not unique.
	h := &test.Harness{
		Test: t,
		Mode: config.MODE_5_SQL,
	}
	h.Init(dataset.PaginateSk, dataset.PaginateNoSk)
	h.Load(dataset.PaginateSk, false, true)
	h.Load(dataset.PaginateNoSk, false, true)

	num := func(item ddb.Item, attrib string) int {
		n, err := strconv.Atoi(item[attrib].Data.(string))
		if err != nil {
			t.Fatalf("%s: %v", attrib, err)
		}
		return n
	}
	key := func(item ddb.Item) string {
		if s, ok := item["s"]; ok {
			return item["p"].Data.(string) + "/" + s.Data.(string)
		}
		return item["p"].Data.(string)
	}

	// expect returns the keys of the dataset rows with g = gVal (any g if
	// empty) in the order that the index walk should return them
	expect := func(ds test.Dataset, index, gVal string, forward bool) []string {
		items := []ddb.Item{}
		for _, row := range ds.Rows {
			if gVal == "" || row.Item["g"].Data == gVal {
				items = append(items, row.Item)
			}
		}
		slices.SortFunc(items, func(a, b ddb.Item) int {
			var c int
			if index != "" {
				c = cmp.Or(c, strings.Compare(a["g"].Data.(string), b["g"].Data.(string)))
			}
			if index == "gsk" {
				c = cmp.Or(c, cmp.Compare(num(a, "n"), num(b, "n")))
			}
			c = cmp.Or(c, strings.Compare(a["p"].Data.(string), b["p"].Data.(string)))
			if ds.SkAttrib != "" {
				c = cmp.Or(c, cmp.Compare(num(a, "s"), num(b, "s")))
			}
			return c
		})
		if !forward {
			slices.Reverse(items)
		}
		keys := make([]string, len(items))
		for i := range items {
			keys[i] = key(items[i])
		}
		return keys
	}

	// paginate returns the keys of all items from all pages
	paginate := func(tableName, index, gVal string, forward bool, limit int32) []string {
		var keys []string
		var startKey ddb.Item
		for page := 1; ; page++ {
			if page > 100 {
				t.Fatal("too many pages; LastEvaluatedKey not advancing?")
			}
			opts := []test.OpOpt{test.WithLimit(limit), test.WithStartKey(startKey)}
			if index != "" {
				opts = append(opts, test.WithIndex(index))
			}
			if gVal == "" {
				h.Scan(tableName, opts...)
			} else {
				opts = append(opts,
					test.WithForward(forward),
					test.WithValues(test.Value(test.V(":g", ddb.S, gVal))),
				)
				h.Query(tableName, "g = :g", opts...)
			}
			for _, item := range h.Result(tableName) {
				keys = append(keys, key(item))
			}
			startKey = h.LastKey()
			if len(startKey) == 0 {
				return keys
			}
		}
	}

	for _, ds := range []test.Dataset{dataset.PaginateSk, dataset.PaginateNoSk} {
		for _, index := range []string{"", "gsk", "gnosk"} {
			for _, gVal := range []string{"", "x", "y"} {
				if index == "" && gVal != "" {
					continue // key cond is on g, which is only in the GSIs
				}
				for _, forward := range []bool{true, false} {
					if gVal == "" && !forward {
						continue // Scan has no direction
					}
					for _, limit := range []int32{1, 2, 3, 100} {
						name := fmt.Sprintf("%s/index=%s/g=%s/forward=%t/limit=%d", ds.TableName, index, gVal, forward, limit)
						t.Run(name, func(t *testing.T) {
							got := paginate(ds.TableName, index, gVal, forward, limit)
							expect := expect(ds, index, gVal, forward)
							if diff := deep.Equal(got, expect); diff != nil {
								t.Errorf("got %v\nexpected %v\n%v", got, expect, diff)
							}
						})
					}
				}
			}
		}
	}
}

func Test_BadInputs(t *testing.T) {
	h := &test.Harness{
		Test: t,
		Mode: config.MODE_5_SQL,
	}
	h.Init(dataset.Albums1)
	table, _ := h.TestTable(dataset.Albums1.TableName)

	c := &http.Client{}
	b := bytes.NewBuffer([]byte(`{"TableName":"` + table + `","Key":{"a":{"bad":"x"}}}`))
	r, err := http.NewRequest("POST", "http://127.0.0.1:7999", b)
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("X-Amz-Target", "DynamoDB_20120810.GetItem")
	resp, err := c.Do(r)
	if err != nil {
		t.Error(err)
	}
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("got HTTP status %d, expected 400", resp.StatusCode)
	}

	// --

	b = bytes.NewBuffer([]byte(`{"TableName":"` + table + `","Key":{"Artist":{"S":9},"Title":{"S":"ok"}}}`))
	r, err = http.NewRequest("POST", "http://127.0.0.1:7999", b)
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("X-Amz-Target", "DynamoDB_20120810.GetItem")
	resp, err = c.Do(r)
	if err != nil {
		t.Error(err)
	}
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("got HTTP status %d, expected 400", resp.StatusCode)
	}

	// --

	b = bytes.NewBuffer([]byte(`{"TableName":"` + table + `","Key":{"Artist":{"N":"9"},"Title":{"S":"ok"}}}`))
	r, err = http.NewRequest("POST", "http://127.0.0.1:7999", b)
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("X-Amz-Target", "DynamoDB_20120810.GetItem")
	resp, err = c.Do(r)
	if err != nil {
		t.Error(err)
	}
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("got HTTP status %d, expected 400", resp.StatusCode)
	}
}

func Test_CreateTable(t *testing.T) {
	h := &test.Harness{
		Test: t,
		Mode: config.MODE_5_SQL,
	}
	h.Init()
	tables := []string{
		filepath.Join(test.Dir, "config", "test01.yaml"),
	}
	cfgs, err := config.LoadTables(test.SysConfig, tables, true)
	test.Nil(t, err)
	for tableName, tc := range cfgs {
		tc.SQL.Node = test.MySQLNode(tableName)
	}

	tc := cfgs["test01"]
	input, err := test.TableDef("test01", tc, config.MODE_5_SQL, nil)
	h.Nil(err)
	mlrd, _ := h.DDB()
	_, err = mlrd.CreateTable(t.Context(), input)
	h.Nil(err)

	tbl := db.NewTable(*tc.DDB, tc.SQL.Node)
	h.DropTable(tbl.Name)
}

// In mode 0, DescribeTable returns the DDB response unchanged. The SDK client
// fails to decode it if timestamps aren't Unix timestamps (numbers).
func Test_DescribeTable_Mode_0_DDB(t *testing.T) { // @AI
	h := &test.Harness{
		Test: t,
		Mode: config.MODE_0_DDB,
	}
	h.Init(dataset.Albums1)
	albums := dataset.Albums1.TableName
	testTable, _ := h.TestTable(albums)
	mlrd, ddbl := h.DDB()
	input := &dynamodb.DescribeTableInput{TableName: aws.String(testTable)}

	got, err := mlrd.DescribeTable(t.Context(), input)
	h.Nil(err)
	expect, err := ddbl.DescribeTable(t.Context(), input)
	h.Nil(err)
	if got.Table.CreationDateTime == nil || got.Table.CreationDateTime.IsZero() {
		t.Errorf("CreationDateTime not set: %v", got.Table.CreationDateTime)
	}
	if diff := deep.Equal(got.Table, expect.Table); diff != nil {
		t.Error(diff)
	}

	// DDB errors are returned unchanged, too: delete the table only in DDB,
	// so mlrd still has it but DDB returns an error
	_, err = ddbl.DeleteTable(t.Context(), &dynamodb.DeleteTableInput{TableName: aws.String(testTable)})
	h.Nil(err)
	_, err = mlrd.DescribeTable(t.Context(), input)
	h.ClientError(err)
	if _, ok := errors.AsType[*types.ResourceNotFoundException](err); !ok {
		t.Errorf("got error %v, expected ResourceNotFoundException", err)
	}

	// Harness cleanup expects the table to exist
	def, err := test.TableDef(testTable, h.TableConfig(albums), config.MODE_0_DDB, nil)
	h.Nil(err)
	_, err = ddbl.CreateTable(t.Context(), def)
	h.Nil(err)
}

func Test_InternalWrite(t *testing.T) {
	h := &test.Harness{
		Test: t,
		Mode: config.MODE_5_SQL,
	}
	ds := dataset.Albums1
	h.Init(ds)
	testTable, _ := h.TestTable(ds.TableName)
	del := &ddb.WriteItem{
		TableName: testTable,
		Key: ddb.Item{
			"Artist": ddb.Value{ddb.S, "test"},
			"Title":  ddb.Value{ddb.S, "test"},
		},
		Type: ddb.W_DEL,
	}
	err := h.API.InternalWrite(t.Context(), del)
	h.Nil(err)
}

func Test_Bad_Expressions(t *testing.T) {
	h := &test.Harness{
		Test: t,
		Mode: config.MODE_5_SQL,
	}
	h.Init(dataset.Albums1)
	albums := dataset.Albums1.TableName

	h.ReturnsError(h.ClientError)
	h.Scan(albums, test.WithFilter("foo"))

	h.ReturnsError(h.ClientError)
	h.Scan(albums, test.WithProjection("foo,,bar"))
}
