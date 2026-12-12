// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package ttl_test

import (
	"context"
	"database/sql"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-test/deep"
	"github.com/mlrd-tech/mlrd/db"
	"github.com/mlrd-tech/mlrd/ddb"
	merr "github.com/mlrd-tech/mlrd/errors"
	"github.com/mlrd-tech/mlrd/mlog"
	"github.com/mlrd-tech/mlrd/test"
	"github.com/mlrd-tech/mlrd/test/dataset"
	"github.com/mlrd-tech/mlrd/ttl"
)

func TestTTL(t *testing.T) {
	h := &test.Harness{
		Test:      t,
		StoreTest: true,
		DataStore: db.MYSQL,
	}
	h.Init(dataset.Reviews1)

	tableName := dataset.Reviews1.TableName
	testTable, _ := h.TestTable(tableName)
	tc := h.TableConfig(tableName)

	mu := &sync.Mutex{}
	s := test.MockShard{
		ConnFunc: func(ctx context.Context) (*sql.Conn, error) { return h.DB.Conn(ctx) },
	}
	ls := db.ShardLease{Shard: s}
	var returned db.ShardLease
	slr := test.MockShardLeaser{
		LeaseFunc: func(_ context.Context, purpose string, d time.Duration) (db.ShardLease, error) {
			mu.Lock()
			defer mu.Unlock()
			ls.Purpose = purpose
			ls.Created = time.Now()
			ls.Expires = time.Now().Add(d)
			return ls, nil
		},
		DoneFunc: func(ls db.ShardLease) {
			mu.Lock()
			defer mu.Unlock()
			returned = ls
		},
	}

	td := db.NewTable(*tc.DDB, tc.SQL.Node)
	readOnly := &atomic.Bool{}

	spec := ttl.Spec{
		Attribute: tc.DDB.TTL,
		Type:      ddb.N,
	}
	h.Nil(spec.Finalize())

	del := fmt.Sprintf("DELETE FROM %s WHERE pk=? LIMIT 1", testTable)
	var gotWrites []*ddb.WriteItem
	write := func(ctx context.Context, input *ddb.WriteItem) merr.Error {
		mu.Lock()
		defer mu.Unlock()
		gotWrites = append(gotWrites, input)
		// Actually delete row to make db.Purge stop looping
		pk := input.Key["id"].Data
		h.DB.ExecContext(t.Context(), del, pk)
		return nil
	}

	j := ttl.NewTTL(td, readOnly, spec, slr, test.GenericNumericPk, write)

	freq := j.Freq()
	if freq != ttl.DefaultFreq {
		t.Errorf("ttl freq %s, espected default %s", freq, ttl.DefaultFreq)
	}

	jtableName, jPurpose, jsubsys := j.Id()
	if jtableName != testTable {
		t.Errorf("ttl job table name %s, expected %s", jtableName, testTable)
	}
	if jPurpose != `ttl-ttl` {
		t.Errorf("ttl purpose %s, expected ttl-ttl", jPurpose)
	}
	if jsubsys != mlog.TTL {
		t.Errorf("ttl subsys %s, expected TTL", jsubsys)
	}

	// Clone dataset and set ttl values in rows
	n := len(dataset.Reviews1.Rows)
	ttlVals := make([]string, n)
	// now = 1793544040
	// row 0 1793544038
	// row 1 1793544037
	// row 2 1793544036 (oldest)
	for i := range n {
		offset := time.Duration((i+2)*-1) * time.Second
		ttlVals[i] = fmt.Sprintf("%d", time.Now().Add(offset).Unix())
	}
	n = 0
	reviews := dataset.Reviews1.Clone(func(r *test.Row) bool {
		r.Item[`ttl`] = ddb.Value{ddb.N, ttlVals[n]}
		n += 1
		return true // keep row
	})
	h.Load(reviews, true, true)

	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	j.Run(ctx)

	if returned.Shard == nil {
		t.Errorf("lease not returned")
	}

	expectWrites := []*ddb.WriteItem{
		{
			TableName:                 testTable,
			Key:                       reviews.Key(reviews.Rows[2]),
			Type:                      ddb.W_DEL,
			ConditionExpression:       "#a <= :val",
			ExpressionAttributeNames:  map[string]string{"#a": tc.DDB.TTL},
			ExpressionAttributeValues: ddb.Item{":val": ddb.Value{ddb.N, ttlVals[2]}},
		},

		{
			TableName:                 testTable,
			Key:                       reviews.Key(reviews.Rows[1]),
			Type:                      ddb.W_DEL,
			ConditionExpression:       "#a <= :val",
			ExpressionAttributeNames:  map[string]string{"#a": tc.DDB.TTL},
			ExpressionAttributeValues: ddb.Item{":val": ddb.Value{ddb.N, ttlVals[1]}},
		},

		{
			TableName:                 testTable,
			Key:                       reviews.Key(reviews.Rows[0]),
			Type:                      ddb.W_DEL,
			ConditionExpression:       "#a <= :val",
			ExpressionAttributeNames:  map[string]string{"#a": tc.DDB.TTL},
			ExpressionAttributeValues: ddb.Item{":val": ddb.Value{ddb.N, ttlVals[0]}},
		},
	}

	mu.Lock()
	if diff := deep.Equal(gotWrites, expectWrites); diff != nil {
		t.Error(diff)
	}
	mu.Unlock()
}

// One failed condition must not stop the purge: the other rows are deleted.
func TestPurgeConditionFails(t *testing.T) { // @AI
	h := &test.Harness{
		Test:      t,
		StoreTest: true,
		DataStore: db.MYSQL,
	}
	h.Init(dataset.Reviews1)
	tableName := dataset.Reviews1.TableName
	testTable, _ := h.TestTable(tableName)
	tc := h.TableConfig(tableName)

	n := 0
	h.Load(dataset.Reviews1.Clone(func(r *test.Row) bool {
		n++
		r.Item["ttl"] = ddb.Value{ddb.N, fmt.Sprint(1000 + n)}
		return true // keep row
	}), true, true)

	writes := 0
	write := func(ctx context.Context, input *ddb.WriteItem) merr.Error {
		writes++
		pk := input.Key["id"].Data
		if writes == 1 { // client renews item just before its delete
			h.DB.ExecContext(t.Context(), "UPDATE "+testTable+" SET item=JSON_SET(item, '$.ttl.N', '9999999999') WHERE pk=?", pk)
			return merr.ErrConditionFails{Cond: input.ConditionExpression}
		}
		h.DB.ExecContext(t.Context(), "DELETE FROM "+testTable+" WHERE pk=?", pk)
		return nil
	}

	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	err := db.Purge(ctx, db.NewTable(*tc.DDB, tc.SQL.Node),
		test.MockShard{ConnFunc: func(ctx context.Context) (*sql.Conn, error) { return h.DB.Conn(ctx) }},
		db.PurgeQuery{
			Column:     db.KeyColumn{Name: "ttl", Code: ddb.N},
			Where:      "ttl < UNIX_TIMESTAMP()",
			Write:      write,
			PrimaryKey: test.GenericNumericPk,
		})
	h.Nil(err)
	if writes != 3 {
		t.Errorf("got %d writes, expected 3", writes)
	}
}
