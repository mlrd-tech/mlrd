// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package heartbeat_test

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-test/deep"
	"github.com/mlrd-tech/mlrd"
	"github.com/mlrd-tech/mlrd/config"
	"github.com/mlrd-tech/mlrd/db"
	"github.com/mlrd-tech/mlrd/ff"
	"github.com/mlrd-tech/mlrd/heartbeat"
	"github.com/mlrd-tech/mlrd/mysql"
	"github.com/mlrd-tech/mlrd/test"
)

func tick(c chan time.Time, t *testing.T) {
	t.Helper()
	select {
	case c <- time.Now():
	default:
		t.Errorf("tick chan not ready")
	}
	time.Sleep(40 * time.Millisecond)
}

func TestBasic(t *testing.T) {
	h := test.Harness{
		Test:      t,
		StoreTest: true,
	}
	h.Init()

	testTable, tbl := h.TestTable("test")
	dbcfg := test.MySQLNode(testTable)
	cfg := heartbeat.Config{}
	cfg.Finalize(tbl.DDB, ff.Set{}, dbcfg)

	hbChan := make(chan time.Time, 1)
	ready1 := &atomic.Bool{}
	ready2 := &atomic.Bool{}
	reapChan := make(chan time.Time, 1)
	heartbeat.Wait = func(d time.Duration) <-chan time.Time {
		switch d {
		case time.Second:
			ready1.Store(true)
			return hbChan
		case 8 * time.Second:
			ready2.Store(true)
			return reapChan
		}
		t.Fatalf("unknown time.Duration passed to Wait: %s", d)
		return nil
	}

	mux := &sync.Mutex{}
	state := heartbeat.State{
		ConfigStep: config.MODE_2_SYNC,
		ReadOnly:   true,
	}
	stateFunc := func() heartbeat.State {
		mux.Lock()
		defer mux.Unlock()
		return state
	}

	online := &atomic.Bool{}
	onlineFunc := func(o bool) {
		online.Store(o)
	}

	t0 := time.Now()
	sqlStore := mysql.NewHeartbeat(tbl, *cfg.SQL)
	hbStore := test.HeartbeatStore{
		Store: sqlStore,
	}
	h.Nil(hbStore.Init(t.Context(), config.MODE_2_SYNC, h.SQLDDL()))

	hb := heartbeat.NewKeeper(tbl.DDB, cfg, hbStore)
	err := hb.Init(t.Context(), stateFunc, onlineFunc)
	h.Nil(err)

	// base +  Harness + heartbeat
	// test -> test1  -> $_hb_test1
	hbTable, _ := hb.Table()
	defer h.DropTable(hbTable)

	rows, err := hbStore.All(t.Context())
	h.Nil(err)
	if len(rows) != 1 {
		t.Fatalf("got %d hb rows, execpted 1: %+v", len(rows), rows)
	}
	r1 := rows[0]
	if r1.LastHeartbeat.Before(t0) {
		t.Fatalf("ts before Init: %+v", r1)
	}
	if r1.LastHeartbeat != r1.Created {
		t.Fatalf("ts != cr after Init: %+v", r1)
	}
	r1.LastHeartbeat = time.Time{}
	cr := r1.Created
	r1.Created = time.Time{}
	expect := db.HeartbeatRow{
		Id:         mlrd.Id,
		ConfigStep: config.MODE_2_SYNC, // set from state func -> Init -> store
		ReadOnly:   true,
		// rs, ws = 0 until started and updated
	}
	if diff := deep.Equal(r1, expect); diff != nil {
		t.Fatal(diff)
	}

	rank, count := hb.Rank()
	if rank != 0 {
		t.Errorf("starting rank %d, expected 0", rank)
	}
	if count != 1 {
		t.Errorf("starting count %d, expected 1", count)
	}

	hb.Start()
	for !ready1.Load() || !ready2.Load() {
		time.Sleep(50 * time.Millisecond)
	}
	t.Log("hb goroutines ready")

	if !online.Load() {
		t.Errorf("online = false after Start, expected true")
	}

	mux.Lock()
	state.ConfigStep = 7 // try to change but it shouldn't b/c cs is static
	state.RunningStep = 8
	state.WaitingStep = 9
	state.ReadOnly = true
	mux.Unlock()

	tick(hbChan, t)
	rows, err = hbStore.All(t.Context())
	h.Nil(err)
	if len(rows) != 1 {
		t.Fatalf("got %d hb rows, execpted 1: %+v", len(rows), rows)
	}
	r2 := rows[0]
	if !r2.LastHeartbeat.After(r1.LastHeartbeat) {
		t.Errorf("heartbeat not updated: %v -> %v", r1.LastHeartbeat, r2.LastHeartbeat)
	}
	if r2.Created != cr {
		t.Errorf("cr changed: %v -> %v", r1.Created, cr)
	}
	r2.LastHeartbeat = time.Time{}
	r2.Created = time.Time{}
	expect = db.HeartbeatRow{
		Id:          mlrd.Id,
		ConfigStep:  config.MODE_2_SYNC, // config step is NOT updated! it's static
		RunningStep: 8,
		WaitingStep: 9,
		ReadOnly:    true,
	}
	if diff := deep.Equal(r2, expect); diff != nil {
		t.Fatal(diff)
	}

	rank, count = hb.Rank()
	if rank != 0 {
		t.Errorf("rank %d, expected 0 after update", rank)
	}
	if count != 1 {
		t.Errorf("starting count %d, expected 1", count)
	}

	// Update ts to make it look dead BUT mlrd won't reap itself so row is
	// still returned
	q := fmt.Sprintf("UPDATE %s SET ts = NOW() - INTERVAL 20 SECOND", hbTable)
	res, err := h.DB.ExecContext(t.Context(), q)
	h.Nil(err)
	n, _ := res.RowsAffected()
	if n == 0 {
		t.Fatal("UPDATE heartbeat ts didn't change a row")
	}

	tick(reapChan, t)
	rows, err = hbStore.All(t.Context())
	h.Nil(err)
	expect = db.HeartbeatRow{
		Id:          mlrd.Id,
		ConfigStep:  config.MODE_2_SYNC, // config step is NOT updated! it's static
		RunningStep: 8,
		WaitingStep: 9,
		ReadOnly:    true,
	}
	if diff := deep.Equal(r2, expect); diff != nil {
		t.Fatal(diff)
	}

	// Add another fake dead instance that should be reaped
	q = fmt.Sprintf("INSERT INTO %s (id,ts) VALUES ('another-id', NOW() - INTERVAL 20 SECOND)", hbTable)
	res, err = h.DB.ExecContext(t.Context(), q)
	h.Nil(err)
	n, _ = res.RowsAffected()
	if n != 1 {
		t.Fatal("INSERT fake instance didn't change a row")
	}

	// Reap the fake dead instance
	tick(reapChan, t)
	rows, err = hbStore.All(t.Context())
	h.Nil(err)
	expect = db.HeartbeatRow{
		Id:          mlrd.Id,
		ConfigStep:  config.MODE_2_SYNC, // config step is NOT updated! it's static
		RunningStep: 8,
		WaitingStep: 9,
		ReadOnly:    true,
	}
	if diff := deep.Equal(r2, expect); diff != nil {
		t.Fatal(diff)
	}

	// Stopping heartbeat should remove the instance
	err = hb.Stop(t.Context())
	h.Nil(err)
	rows, err = hbStore.All(t.Context())
	h.Nil(err)
	if len(rows) != 0 {
		t.Errorf("got %d rows after Stop, expected 0: %+v", len(rows), rows)
	}
}
