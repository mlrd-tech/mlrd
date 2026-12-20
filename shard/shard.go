// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

// Package shard provides sharding implementations; the default is MonoShard.
// Sharding is used primarily by background jobs (bg) for per-shard work, like
// TTL deletes.
package shard

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/mlrd-tech/mlrd/db"
	"github.com/mlrd-tech/mlrd/ff"
	"github.com/mlrd-tech/mlrd/util"
)

// Inventory returns a list of shards. It's used by the Leaser to lease
// shards to backgrounds jobs, like TTL deletes. MonoShard is the default
// Inventory: one table on one database server. Inventory is method-specific
// (e.g. a Vitess Inventory knows how to obtain the list of Vitess shards
// and connect to each one).
type Inventory interface {
	Shards() ([]Shard, error)
	Refresh(context.Context) error
}

// Shard is one logical database shard of a single table. The Conn method must
// provide a sql.Conn directly to the shard.
type Shard interface {
	Id() string
	Conn(context.Context) (*sql.Conn, error)
}

// Lease is a time-bounded non-exclusive lease of a shard for a purpose
// (e.g. TTL deletes). Therefore, a shard lease is a pair: <purpose, shard>.
// The same unique purpose spans all shards. The Leaser determines if a single
// mlrd can lease mulitiple shards at once for the same purpose at the same
// time--currently, shard.Leaser allows this.
type Lease struct {
	// Lease details
	Purpose string
	Shard   Shard
	Created time.Time
	Expires time.Time

	// Leaser internal lease identifier
	LeaseNo int

	// Lease holder sets true if work completed successfully
	OK bool
}

var (
	ErrNoShardsReady = errors.New("no shards ready")
	ErrNoMoreLeases  = errors.New("no more leases")
)

// Leaser leases database shards for distributed fleet-wide work, like TTL
// deletes. Leaser is per-table like Shard. The leaser is responsible for
// keeping an up-to-date list of shards (from a db.ShardInventory) and leasing
// them to background jobs on demand so that all shards are eventually covered
// (e.g. round-robin assignment of leases). It's also responsible for releasing
// expired leases (e.g. in case the worker crashes). Done must be called after
// obtaining a lease with Lease. A shard might leased for different purpsoses
// (overlapping work is allowed) so shard work must be designed for concurrency
// and overlap.
type Leaser interface {
	// Lease returns the next ShardLease for a given purpose that hasn't been
	// successfully worked since the given duration. The duration prevents
	// overworking a shard. For example, if 20 mlrd are deployed but the table
	// isn't sharded, all 20 try to work the single table (MonoShard), which is
	// overkill. The common duration use case is ttl.Spec.Freq: a shard
	// needs to be checked only once per frequency. On a MonoShard, this
	// means 1/20 mlrd obtains the lease per frequency; the rest do nothing.
	Lease(context.Context, string, time.Duration) (Lease, error)

	// Done releases the shard lease; it must be called after Lease. If OK is
	// true, the work completed and the shard is marked "worked" so it's not
	// re-leased until the Lease duration passes; else, it's "worked" timestamp
	// isn't updated so it can be re-leased and retried sooner.
	Done(Lease)

	// Refresh makes the leaser update its internal list of shards from its
	// ShardInventory. The leaser updates automatically, but if shards change
	// different mlrd instances can be come out of sync.
	Refresh(context.Context) error

	Stop(context.Context) error

	Table() (string, string)
}

// Config is the config that specifies how the databases is sharded. mlrd
// treats every database as sharded, so a nil (not set) config defaults to
// a MonoShard: a pseudo-sharding method that implements all the sharding
// interfaces for only 1 logical and physical database table. Else if Method
// is set, the method-specific sharding config is set in Config.
type Config struct {
	Method string
	Config map[string]any
	Lease  LeaseConfig
}

type LeaseConfig struct {
	SQL *db.Node
}

func (c *Config) Finalize(tableName string, flags ff.Set, node db.Node) error {
	util.SetEnvVars(c)

	switch c.Method {
	case `mono`:
		// Nothing to validate, doesn't use Config
	case "":
		c.Method = "mono" // default
	default:
		return fmt.Errorf("unknown method: %s", c.Method)
	}

	if c.Lease.SQL == nil {
		c.Lease.SQL = &node
	}
	if err := c.Lease.SQL.Finalize(tableName, flags); err != nil {
		return fmt.Errorf("lease.sql: %s", err)
	}

	return nil
}
