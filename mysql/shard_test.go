// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package mysql_test

import (
	"slices"
	"testing"
	"time"

	"github.com/mlrd-tech/mlrd"
	"github.com/mlrd-tech/mlrd/db"
	"github.com/mlrd-tech/mlrd/mysql"
	"github.com/mlrd-tech/mlrd/store"
	"github.com/mlrd-tech/mlrd/test"
)

func TestShard(t *testing.T) {
	h := &test.Harness{
		Test:      t,
		StoreTest: true,
		DataStore: db.MYSQL,
	}
	h.Init()

	testTable, tbl := h.TestTable("test")
	node := test.MySQLNode(testTable)
	s := mysql.NewShardLease(tbl, node)
	h.Nil(s.Init(t.Context()))

	defer h.DropTable(s.Table())

	got, err := s.All(t.Context())
	h.Nil(err)
	expect := []store.ShardLeaseRow{}
	h.Equal(got, expect)

	for range 2 {
		err = s.Add(t.Context(), "ttl", []string{"s1", "s2"})
		h.Nil(err)
	}

	got, err = s.All(t.Context())
	h.Nil(err)
	expect = []store.ShardLeaseRow{
		{Purpose: "ttl", Shard: "s1"},
		{Purpose: "ttl", Shard: "s2"},
	}
	h.Equal(got, expect)

	// Claimed can't be predicted exactly because the second can tick over before
	// Claim runs, so check that it's between before and after. MySQL NOW() drops
	// fractional seconds, so truncate before; Round can round up (wrong).
	before := time.Now().UTC().Truncate(time.Second)
	sl1, err := s.Claim(t.Context(), "ttl", 11*time.Second)
	h.Nil(err)
	after := time.Now().UTC()

	got, err = s.All(t.Context())
	h.Nil(err)
	expect = []store.ShardLeaseRow{
		{Purpose: "ttl", Shard: "s1"},
		{Purpose: "ttl", Shard: "s2"},
	}
	i := slices.IndexFunc(expect, func(r store.ShardLeaseRow) bool { return r.Shard == sl1.Shard })
	if i == -1 || len(got) != len(expect) {
		t.Fatalf("claimed %+v, got rows %+v, expected s1 or s2", sl1, got)
	}
	claimed := got[i].Claimed
	if claimed.Before(before) || claimed.After(after) {
		t.Errorf("claimed at %s, expected between %s and %s", claimed, before, after)
	}
	expect[i].Owner = mlrd.Id
	expect[i].Claimed = claimed
	expect[i].Expires = claimed.Add(11 * time.Second) // same NOW() as claimed
	h.Equal(got, expect)

	sl2, err := s.Claim(t.Context(), "ttl", 22*time.Second)
	h.Nil(err)
	switch sl1.Shard {
	case "s1":
		if sl2.Shard != "s2" {
			t.Errorf("sl2=%s, expected s2: %+v", sl2.Shard, sl2)
		}
	case "s2":
		if sl2.Shard != "s1" {
			t.Errorf("sl2=%s, expected s1: %+v", sl2.Shard, sl2)
		}
	default:
		t.Errorf("got shard %s, expected s1 or s2: %+v", sl1.Shard, sl1)
	}
}
