// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package shard

import (
	"context"
	"database/sql"

	"github.com/mlrd-tech/mlrd/db"
)

// MonoShard is the default sharding method: one table on one database server.
// It implements the sharding interfaces, which is pretty simple and easy since
// it's all the same: mono. Effictively, this means the table is not sharded,
// but mlrd is built for sharding, so everythign presuming sharding. MonoShard
// therefore avoids special case sharded/not-sharded code.
type MonoShard struct {
	tableName string
	db        *sql.DB
}

var (
	_ db.ShardInventory = &MonoShard{}
	_ db.Shard          = &MonoShard{}
)

func NewMonoShard(ctx context.Context, tableName string, cfg *db.Sharding) (*MonoShard, error) {
	m := &MonoShard{
		tableName: tableName,
	}

	var err error
	m.db, err = db.ConnectAux(cfg.Lease.SQL, tableName)
	if err != nil {
		return nil, err
	}

	return m, nil
}

// db.ShardInventory methods

func (m *MonoShard) Shards() ([]db.Shard, error)       { return []db.Shard{m}, nil }
func (m *MonoShard) Refresh(ctx context.Context) error { return nil }

// db.Shard interface methods

func (m *MonoShard) Id() string                                  { return m.tableName + `/mono` }
func (m *MonoShard) Conn(ctx context.Context) (*sql.Conn, error) { return m.db.Conn(ctx) }
