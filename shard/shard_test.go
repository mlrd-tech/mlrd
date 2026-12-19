// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package shard_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/go-test/deep"
	"github.com/mlrd-tech/mlrd/db"
	"github.com/mlrd-tech/mlrd/mysql"
	"github.com/mlrd-tech/mlrd/shard"
	"github.com/mlrd-tech/mlrd/test"
)

func Test_ShardLeaser_Lease(t *testing.T) {
	h := &test.Harness{
		Test:      t,
		StoreTest: true,
		DataStore: db.MYSQL,
	}
	h.Init()

	_, tbl := h.TestTable("test")
	node := test.MySQLNode(tbl.DDB)
	cfg := &db.Sharding{
		Method: `mono`,
		Lease:  db.Lease{SQL: node},
	}

	monoShard, err := shard.NewMonoShard(t.Context(), "test", cfg)
	h.Nil(err)

	sls := mysql.NewShardLease(tbl, node)
	h.Nil(sls.Init(t.Context(), h.SQLDDL()))

	lsr, err := shard.NewLeaser(t.Context(), monoShard, sls, tbl, cfg)
	h.Nil(err)
	defer close(lsr.StopChan) // stop background refresh goroutine
	slTable, _ := lsr.Table()
	defer h.DropTable(slTable)

	select {
	case <-lsr.RefreshedChan:
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for shard leaser do first refresh")
	}

	purpose := "lsr-lease-test"

	sl1, err := lsr.Lease(t.Context(), purpose, 101*time.Second)
	h.Nil(err)
	t.Logf("lease: %+v", sl1)
	if sl1.Purpose != purpose {
		t.Errorf("got lease purpose=%s, expected %s", sl1.Purpose, purpose)
	}
	if sl1.Shard == nil {
		t.Fatal("got nil Shard, expected db.Shard value")
	}
	if sl1.Shard.Id() != monoShard.Id() {
		t.Errorf("got Shard.Id=%s, expected %s", sl1.Shard.Id(), monoShard.Id())
	}

	gotActive := lsr.Active()
	expectActive := [][]string{
		{purpose, monoShard.Id()},
	}
	if diff := deep.Equal(gotActive, expectActive); diff != nil {
		t.Error(diff)
	}

	sl2, err := lsr.Lease(t.Context(), purpose, 101*time.Second)
	if err == nil || err != db.ErrNoMoreLeases {
		t.Errorf("got error 'dv' on re-lease, expected ErrNoMoreLeases: %s", err)
	}
	if sl2.Shard != nil {
		t.Errorf("got Shard on failed re-lease, expected nil")
	}

	lsr.Done(sl1)

	gotActive = lsr.Active()
	expectActive = [][]string{}
	if diff := deep.Equal(gotActive, expectActive); diff != nil {
		t.Error(diff)
	}

	sl3, err := lsr.Lease(t.Context(), purpose, 103*time.Second)
	h.Nil(err)
	if sl3.Shard.Id() != monoShard.Id() {
		t.Errorf("got Shard.Id=%s, expected %s", sl3.Shard.Id(), monoShard.Id())
	}
}

func getShards(t *testing.T, store db.ShardLeaseStore) []string {
	all, err := store.All(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	vals := make([]string, len(all))
	for i, l := range all {
		vals[i] = l.Purpose + "/" + l.Shard
	}
	return vals
}

func Test_ShardLeaser_Refresh(t *testing.T) {
	h := &test.Harness{
		Test:      t,
		StoreTest: true,
		DataStore: db.MYSQL,
	}
	h.Init()

	_, tbl := h.TestTable("test")
	node := test.MySQLNode(tbl.DDB)
	cfg := &db.Sharding{
		Method: `mono`,
		Lease:  db.Lease{SQL: node},
	}

	s1 := test.MockShard{IdFunc: func() string { return "s1" }}
	s2 := test.MockShard{IdFunc: func() string { return "s2" }}
	shards := []db.Shard{s1}
	mu := &sync.Mutex{}
	mockShards := test.MockShardInventory{
		RefreshFunc: func(context.Context) error { return nil },
		ShardsFunc: func() ([]db.Shard, error) {
			mu.Lock()
			defer mu.Unlock()
			return shards, nil
		},
	}

	sls := mysql.NewShardLease(tbl, node)
	h.Nil(sls.Init(t.Context(), h.SQLDDL()))

	lsr, err := shard.NewLeaser(t.Context(), mockShards, sls, tbl, cfg)
	h.Nil(err)
	defer close(lsr.StopChan) // stop background refresh goroutine
	slTable, _ := lsr.Table()
	defer h.DropTable(slTable)

	select {
	case <-lsr.RefreshedChan:
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for shard leaser do first refresh")
	}

	purpose := "lsr-refresh-test"

	sl1, err := lsr.Lease(t.Context(), purpose, 101*time.Second)
	h.Nil(err)

	gotShards := getShards(t, lsr.Store())
	expectShards := []string{purpose + "/" + s1.Id()}
	if diff := deep.Equal(gotShards, expectShards); diff != nil {
		t.Error(diff)
	}

	mu.Lock()
	shards = append(shards, s2) // add s2
	mu.Unlock()

	lsr.Refresh(t.Context())
	select {
	case <-lsr.RefreshedChan:
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for shard leaser refresh")
	}

	gotShards = getShards(t, lsr.Store())
	expectShards = []string{
		purpose + "/" + s1.Id(),
		purpose + "/" + s2.Id(), // added
	}
	if diff := deep.Equal(gotShards, expectShards); diff != nil {
		t.Error(diff)
	}

	// Remove s1 before it's job is done, so it shouldn't be deleted becuase
	// the job still holds a claim
	mu.Lock()
	shards = []db.Shard{s2}
	mu.Unlock()

	lsr.Refresh(t.Context())
	select {
	case <-lsr.RefreshedChan:
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for shard leaser refresh")
	}

	gotShards = getShards(t, lsr.Store())
	expectShards = []string{
		purpose + "/" + s1.Id(), // still here because it's claimed by sl1
		purpose + "/" + s2.Id(),
	}
	if diff := deep.Equal(gotShards, expectShards); diff != nil {
		t.Error(diff)
	}

	// Make job1 done and now s1 should be removed
	lsr.Done(sl1)
	lsr.Refresh(t.Context())
	select {
	case <-lsr.RefreshedChan:
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for shard leaser refresh")
	}

	gotShards = getShards(t, lsr.Store())
	expectShards = []string{
		// s1 gone now
		purpose + "/" + s2.Id(),
	}
	if diff := deep.Equal(gotShards, expectShards); diff != nil {
		t.Error(diff)
	}
}
