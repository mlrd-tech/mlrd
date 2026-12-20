// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package test

import (
	"context"
	"database/sql"
	"time"

	"github.com/mlrd-tech/mlrd/bg"
	"github.com/mlrd-tech/mlrd/db"
	"github.com/mlrd-tech/mlrd/ddb"
	"github.com/mlrd-tech/mlrd/expr"
	"github.com/mlrd-tech/mlrd/heartbeat"
	"github.com/mlrd-tech/mlrd/mlog"
	"github.com/mlrd-tech/mlrd/shard"
)

type MockAliases struct {
	Attribs map[string]string
	Values  ddb.Item
}

var _ ddb.NameValue = MockAliases{}

var NoAliases = MockAliases{}

func (a MockAliases) Name(t expr.Token) string {
	return ddb.RealName(t, a.Attribs)
}

func (a MockAliases) Value(t expr.Token) ddb.Value {
	return ddb.RealValue(t, a.Values)
}

// --------------------------------------------------------------------------

type HeartbeatKeeper struct {
	Keeper       heartbeat.Keeper
	InitFunc     func(context.Context, func() heartbeat.State, func(bool)) error
	StartFunc    func()
	StopFunc     func(context.Context) error
	RankFunc     func() (r int, n int)
	AllReadyFunc func(ctx context.Context, step byte) error
	TableFunc    func() (string, string)
}

var _ heartbeat.Keeper = HeartbeatKeeper{}

func (m HeartbeatKeeper) Init(ctx context.Context, s func() heartbeat.State, o func(bool)) error {
	if m.InitFunc != nil {
		return m.InitFunc(ctx, s, o)
	}
	return m.Keeper.Init(ctx, s, o)
}

func (m HeartbeatKeeper) Start() {
	if m.StartFunc != nil {
		m.StartFunc()
	} else {
		m.Keeper.Start()
	}
}

func (m HeartbeatKeeper) Stop(ctx context.Context) error {
	if m.StopFunc != nil {
		return m.StopFunc(ctx)
	}
	return m.Keeper.Stop(ctx)
}

func (m HeartbeatKeeper) Rank() (int, int) {
	if m.RankFunc != nil {
		return m.RankFunc()
	}
	return m.Keeper.Rank()
}

func (m HeartbeatKeeper) AllReady(ctx context.Context, step byte) error {
	if m.AllReadyFunc != nil {
		return m.AllReadyFunc(ctx, step)
	}
	return m.Keeper.AllReady(ctx, step)
}

func (m HeartbeatKeeper) Table() (string, string) {
	if m.TableFunc != nil {
		return m.TableFunc()
	}
	return m.Keeper.Table()
}

// --------------------------------------------------------------------------

type HeartbeatStore struct {
	Store         db.HeartbeatStore
	InitFunc      func(context.Context, byte, db.DDL) error
	TableFunc     func() (string, string)
	UpdateFunc    func(ctx context.Context, runStep, waitStep byte, readOnly bool) error
	RemoveOneFunc func(ctx context.Context, mlrdId string) error
	ReapDeadFunc  func(ctx context.Context, d time.Duration) (int, error)
	AllFunc       func(context.Context) ([]db.HeartbeatRow, error)
}

var _ db.HeartbeatStore = HeartbeatStore{}

func (m HeartbeatStore) Init(ctx context.Context, configStep byte, ddl db.DDL) error {
	if m.InitFunc != nil {
		return m.InitFunc(ctx, configStep, ddl)
	}
	return m.Store.Init(ctx, configStep, ddl)
}

func (m HeartbeatStore) Table() (string, string) {
	if m.TableFunc != nil {
		return m.TableFunc()
	}
	return m.Store.Table()
}

func (m HeartbeatStore) Update(ctx context.Context, runStep, waitStep byte, readOnly bool) error {
	if m.UpdateFunc != nil {
		return m.UpdateFunc(ctx, runStep, waitStep, readOnly)
	}
	return m.Store.Update(ctx, runStep, waitStep, readOnly)
}

func (m HeartbeatStore) RemoveOne(ctx context.Context, mlrdId string) error {
	if m.RemoveOneFunc != nil {
		return m.RemoveOneFunc(ctx, mlrdId)
	}
	return m.Store.RemoveOne(ctx, mlrdId)
}

func (m HeartbeatStore) ReapDead(ctx context.Context, d time.Duration) (int, error) {
	if m.ReapDeadFunc != nil {
		return m.ReapDeadFunc(ctx, d)
	}
	return m.Store.ReapDead(ctx, d)
}

func (m HeartbeatStore) All(ctx context.Context) ([]db.HeartbeatRow, error) {
	if m.AllFunc != nil {
		return m.AllFunc(ctx)
	}
	return m.Store.All(ctx)
}

// ----------------------------------------------------------------------------

type MockShardLeaser struct {
	L           shard.Leaser
	LeaseFunc   func(context.Context, string, time.Duration) (shard.Lease, error)
	DoneFunc    func(shard.Lease)
	RefreshFunc func(context.Context) error
	StopFunc    func(context.Context) error
	TableFunc   func() (string, string)
}

var _ shard.Leaser = MockShardLeaser{}

func (m MockShardLeaser) Lease(ctx context.Context, purpose string, d time.Duration) (shard.Lease, error) {
	if m.LeaseFunc != nil {
		return m.LeaseFunc(ctx, purpose, d)
	}
	return m.L.Lease(ctx, purpose, d)
}

func (m MockShardLeaser) Done(sl shard.Lease) {
	if m.LeaseFunc != nil {
		m.DoneFunc(sl)
		return
	}
	m.L.Done(sl)
}

func (m MockShardLeaser) Refresh(ctx context.Context) error {
	if m.RefreshFunc != nil {
		return m.RefreshFunc(ctx)
	}
	return m.L.Refresh(ctx)
}

func (m MockShardLeaser) Stop(ctx context.Context) error {
	if m.StopFunc != nil {
		return m.StopFunc(ctx)
	}
	return m.L.Stop(ctx)
}

func (m MockShardLeaser) Table() (string, string) {
	if m.TableFunc != nil {
		return m.TableFunc()
	}
	return m.L.Table()
}

// --------------------------------------------------------------------------

type MockShardInventory struct {
	I           shard.Inventory
	RefreshFunc func(context.Context) error
	ShardsFunc  func() ([]shard.Shard, error)
}

var _ shard.Inventory = MockShardInventory{}

func (m MockShardInventory) Refresh(ctx context.Context) error {
	if m.RefreshFunc != nil {
		return m.RefreshFunc(ctx)
	}
	return m.I.Refresh(ctx)
}

func (m MockShardInventory) Shards() ([]shard.Shard, error) {
	if m.ShardsFunc != nil {
		return m.ShardsFunc()
	}
	return m.I.Shards()
}

// --------------------------------------------------------------------------

type MockShard struct {
	S        shard.Shard
	IdFunc   func() string
	ConnFunc func(context.Context) (*sql.Conn, error)
}

var _ shard.Shard = MockShard{}

func (m MockShard) Id() string {
	if m.IdFunc != nil {
		return m.IdFunc()
	}
	return m.S.Id()
}

func (m MockShard) Conn(ctx context.Context) (*sql.Conn, error) {
	if m.ConnFunc != nil {
		return m.ConnFunc(ctx)
	}
	return m.S.Conn(ctx)
}

// --------------------------------------------------------------------------

type MockJob struct {
	Job      bg.Job
	IdFunc   func() (tableName, purpose string, s mlog.Subsys)
	FreqFunc func() time.Duration
	RunFunc  func(context.Context)
}

var _ bg.Job = MockJob{}

func (m MockJob) Id() (tableName, purpose string, s mlog.Subsys) {
	if m.IdFunc != nil {
		return m.IdFunc()
	}
	return m.Job.Id()
}

func (m MockJob) Freq() time.Duration {
	if m.FreqFunc != nil {
		return m.FreqFunc()
	}
	return m.Job.Freq()
}

func (m MockJob) Run(ctx context.Context) {
	if m.RunFunc != nil {
		m.RunFunc(ctx)
		return
	}
	m.Job.Run(ctx)
}

// --------------------------------------------------------------------------

type MockIndexer map[string]ddb.Value

var _ ddb.Indexer = MockIndexer{}

func (m MockIndexer) Column(a string) (string, ddb.Code) {
	v, ok := m[a]
	if !ok {
		return "", ddb.ZERO
	}
	return v.Data.(string), v.Code
}
