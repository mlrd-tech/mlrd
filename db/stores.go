// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

// Package store provides high-level mlrd data store interfaces and structures.
// The conceptual stack is: sql.DB -> mlrd/db -> mlrd/store. SQL is the main
// interface that defines what a lower-level data store (MySQL, Postgres, etc.)
// must satisfy to serve data request.
package db

import (
	"context"
	"sync"
	"time"

	"github.com/mlrd-tech/mlrd/ddb"
	merr "github.com/mlrd-tech/mlrd/errors"
)

type ResultSet struct {
	Items   []ddb.Item
	Count   int // SELECT COUNT(*) / ReturnValues=COUNT
	LastKey ddb.Item
}

/*
	DDB					SQL Store
	---------------		---------
	GetItem				GetOne
	PutItem				InsertOne
	UpdateItem			UpdateOne
	DeleteItem			DeleteOne
	BatchGetItem		GetMany
	Query				Select
	Scan				Select
	BatchWriteItem		InsertOne|DeleteOne
	TransactGetItems	GetAll
	TransactWriteItems	WriteAll
*/

type DataStore interface {
	Init(context.Context, DDL) error

	// Table returns the fully-qualified, quoted, and escape table name
	// and CREATE TABLE definition. The former is for tests to drop temp
	// test tables. The latter is for mlrd --tables.
	Table() (string, string)

	// AlterIndex adds (true) or removes (false) an index and its columns
	// using the DDL.
	AlterIndex(bool, *ddb.Index, DDL) error

	GetOne(context.Context, *ddb.GetItemInput) (ddb.Item, merr.Error)
	Select(context.Context, *ddb.Select) (ResultSet, merr.Error)

	LockRow(ctx context.Context, pk [2]any, write bool) (*Tx, merr.Error)
	InsertOne(context.Context, *ddb.WriteItem) (out *ddb.WriteItemOutput, werr merr.Error)
	UpdateOne(context.Context, *ddb.WriteItem) (out *ddb.WriteItemOutput, werr merr.Error)
	DeleteOne(context.Context, *ddb.WriteItem) (out *ddb.WriteItemOutput, werr merr.Error)

	// GetMany reads a batch of items in parallel and, on success, returns
	// items read and not read. These two return values are mutually exclusive
	// with the error. Therefore, on error, items read and not read are invalid
	// (should be nil) and caller should redo the whole batch. If the context
	// expires, the store can either return items read and not read, or return
	// the context error.
	//
	// The store must use Parallel to limit in-flight queries; however, the
	// store is not required to execute reads in separate queries.
	GetMany(context.Context, *ddb.BatchItems, Parallel) ([]ddb.Item, []ddb.Item, merr.Error)

	// WriteMany writes a batch of items in parallel and, on success, returns
	// items not written. This return value is mutually exclusive with the
	// error. Therefore, on error, items not written is invalid (should be nil)
	// and caller should redo the whole batch. If the context expires the store
	// can either return items not written, or return the context error.
	//
	// The store must use Parallel to limit in-flight queries; however, the
	// store is not required to execute writes in separate queries.
	WriteMany(context.Context, []ddb.BatchWrite, Parallel) ([]ddb.BatchWrite, merr.Error)

	// GetAll(context.Context, *ddb.BatchItems) ([]ddb.Item, merr.Error)
	// WriteAll(context.Context, []ddb.BatchWrite) ([]ddb.BatchWrite, merr.Error)
}

type Parallel struct {
	sem chan struct{}
	wg  *sync.WaitGroup
}

func NewParallel(n int) Parallel {
	if n == 0 {
		n = 1
	}
	sem := make(chan struct{}, n)
	for range n {
		sem <- struct{}{}
	}
	return Parallel{
		sem: sem,
		wg:  &sync.WaitGroup{},
	}
}

func (p Parallel) Next() {
	<-p.sem
	p.wg.Add(1)
}

func (p Parallel) Done() {
	p.wg.Done()
	p.sem <- struct{}{}
}

func (p Parallel) Wait() {
	p.wg.Wait()
}

// Slice is a thread-safe []T used to append items from parallel batch gets
// and writes. For example:
//
//	var redo store.Slice[ddb.BatchWrite]
//	redo.Append(...)
//
// Multiple goroutine can redo.Append in parallel.
type Slice[T any] struct {
	sync.Mutex
	s []T
}

func (r *Slice[T]) Append(s ...T) {
	r.Lock()
	r.s = append(r.s, s...)
	r.Unlock()
}

func (r *Slice[T]) Slice() []T {
	r.Lock()
	defer r.Unlock()
	return append([]T(nil), r.s...)
}

// --------------------------------------------------------------------------

// Heartbeat stores heartbeat rows. It's used by the heartbeat.Keeper singleton
// mostly for migrations during which the fleet needs to roll in unison.
type HeartbeatStore interface {
	Init(ctx context.Context, configStep byte, ddl DDL) error
	Table() (string, string)
	Update(ctx context.Context, runStep, waitStep byte, readOnly bool) error
	RemoveOne(ctx context.Context, mlrdId string) error
	ReapDead(ctx context.Context, d time.Duration) (int, error)
	All(context.Context) ([]HeartbeatRow, error)
}

type HeartbeatRow struct {
	Id            string
	ConfigStep    byte
	RunningStep   byte
	WaitingStep   byte
	ReadOnly      bool
	Created       time.Time
	LastHeartbeat time.Time
}

type HeartbeatById []HeartbeatRow

func (a HeartbeatById) Len() int           { return len(a) }
func (a HeartbeatById) Swap(i, j int)      { a[i], a[j] = a[j], a[i] }
func (a HeartbeatById) Less(i, j int) bool { return a[i].Id < a[j].Id }

// --------------------------------------------------------------------------

// ShardLeaseStore stores database shards and grants exclusive leases to
// background jobs (like TTL deletes). The Add/Remove methods are used by a
// db.ShardLeaser to keep the list up to date. The Lease/Done methods are used
// by background jobs to distribute and limit work across shards.
type ShardLeaseStore interface {
	Init(context.Context, DDL) error
	Table() (string, string)

	All(context.Context) ([]ShardLeaseRow, error)
	Add(ctx context.Context, purpose string, shardsIds []string) error
	Remove(ctx context.Context, shardId string) error

	// Claim tries to claim only 1 shard lease row for the given purpose that
	// hasn't been claimed since the given duration. If a row (shard lease) is
	// found, it's updated with the mlrd.Id and returned. Else, it returns
	// errors.ErrNoShardsReady (presuming no general error occurs). The caller
	// is responsible for calling Release.
	Claim(ctx context.Context, purpose string, d time.Duration) (ShardLeaseRow, error)

	// Release releases the shard lease row. If ok is true, work was completed
	// successfull so last worked time is set to now; else, the time isn't
	// updated so another call to Claim can retry work.
	Release(ctx context.Context, r ShardLeaseRow, ok bool) error
}

type ShardLeaseRow struct {
	Id         uint
	Purpose    string
	Shard      string
	Owner      string
	Claimed    time.Time
	Expires    time.Time
	LastWorked time.Time
}
