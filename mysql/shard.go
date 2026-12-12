// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package mysql

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/mlrd-tech/mlrd"
	"github.com/mlrd-tech/mlrd/db"
	"github.com/mlrd-tech/mlrd/store"
)

type ShardLease struct {
	tbl db.Table
	my  db.Node
	db  *sql.DB
}

var _ store.ShardLease = &ShardLease{}

func NewShardLease(tbl db.Table, node db.Node) *ShardLease {
	return &ShardLease{
		tbl: db.NewInternalTable("shards", tbl),
		my:  node,
	}
}

func (sl *ShardLease) Table() string { return sl.tbl.Name }

const shardTableDef = `CREATE TABLE IF NOT EXISTS %s (
  id			int unsigned AUTO_INCREMENT PRIMARY KEY,
  purpose		varchar(100) NOT NULL,
  shard			varchar(200) NOT NULL,
  mlrd_id		varchar(200) NULL DEFAULT NULL,
  claimed		timestamp    NULL DEFAULT NULL,
  expires		timestamp    NULL DEFAULT NULL,
  last_worked	timestamp    NULL DEFAULT NULL,
  UNIQUE KEY (purpose, shard)
)`

func (sl *ShardLease) Init(ctx context.Context) error {
	var err error
	sl.db, err = db.ConnectAux(sl.my, sl.tbl.DDB)
	if err != nil {
		return err
	}
	exists, err := tableExists(sl.db, sl.tbl)
	if err != nil {
		return err
	}
	if !exists {
		q := fmt.Sprintf(shardTableDef, sl.tbl.Name)
		_, err = sl.db.ExecContext(ctx, q)
		if err != nil {
			return err
		}
	}
	return nil
}

func (sl *ShardLease) All(ctx context.Context) ([]store.ShardLeaseRow, error) {
	return sl.get(ctx, "", nil)
}

func (sl *ShardLease) Add(ctx context.Context, purpose string, shardIds []string) error {
	q := `INSERT INTO ` + sl.tbl.Name + ` (purpose, shard) VALUES (?, ?)`
	for _, shardId := range shardIds {
		_, err := sl.db.ExecContext(ctx, q, purpose, shardId)
		if err != nil && mysqlErrorCode(err) != duplicateKeyError {
			return err
		}
	}
	return nil
}

func (sl *ShardLease) Remove(ctx context.Context, shardId string) error {
	q := `DELETE FROM ` + sl.tbl.Name + ` WHERE shard=? AND claimed IS NULL`
	_, err := sl.db.ExecContext(ctx, q, shardId)
	return err
}

func (sl *ShardLease) Claim(ctx context.Context, purpose string, d time.Duration) (store.ShardLeaseRow, error) {
	sec := d.Round(time.Second).Seconds()
	r := store.ShardLeaseRow{}

	tx, err := sl.db.BeginTx(ctx, nil)
	if err != nil {
		return r, err
	}
	defer tx.Rollback()

	q1 := `SELECT id, purpose, shard, IFNULL(mlrd_id, ''), claimed, expires, last_worked FROM ` + sl.tbl.Name + ` WHERE purpose=? AND (
	(claimed IS NULL AND last_worked < NOW() - INTERVAL ? SECOND) OR
	(claimed IS NULL AND last_worked IS NULL) OR
	(claimed IS NOT NULL AND expires < NOW())
) LIMIT 1 FOR UPDATE SKIP LOCKED`

	var claimed, expires, last sql.NullTime
	err = tx.QueryRowContext(ctx, q1, purpose, sec).Scan(
		&r.Id,
		&r.Purpose,
		&r.Shard,
		&r.Owner,
		&claimed,
		&expires,
		&last,
	)
	if err != nil {
		if err == sql.ErrNoRows {
			return r, nil
		}
		return r, err
	}

	if claimed.Valid {
		r.Claimed = claimed.Time
	}
	if expires.Valid {
		r.Expires = expires.Time
	}
	if last.Valid {
		r.LastWorked = last.Time
	}

	q2 := `UPDATE ` + sl.tbl.Name + ` SET mlrd_id=?, claimed=NOW(), expires=NOW() + INTERVAL ? SECOND WHERE id=?`
	_, err = tx.ExecContext(ctx, q2, mlrd.Id, sec, r.Id)
	if err != nil {
		r.Id = 0 // make sure caller doesn't mistake this for a real lease
		return r, err
	}

	if err := tx.Commit(); err != nil {
		r.Id = 0 // make sure caller doesn't mistake this for a real lease
		return r, err
	}

	return r, nil
}

func (sl *ShardLease) Release(ctx context.Context, r store.ShardLeaseRow, ok bool) error {
	if r.Id == 0 {
		return fmt.Errorf("invalid shard lease: Id=0: %+v", sl)
	}
	q := `UPDATE ` + sl.tbl.Name + ` SET mlrd_id=NULL, claimed=NULL, expires=NULL, last_worked=IF(?,NOW(),last_worked) WHERE id=?`
	_, err := sl.db.ExecContext(ctx, q, ok, r.Id)
	return err
}

func (sl *ShardLease) get(ctx context.Context, where string, args []any) ([]store.ShardLeaseRow, error) {
	q := "SELECT purpose, shard, IFNULL(mlrd_id, ''), claimed, expires, last_worked FROM " + sl.tbl.Name
	if where != "" {
		q += " WHERE " + where
	} else {
		q += " ORDER BY purpose, shard"
	}
	rows, err := sl.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	all := []store.ShardLeaseRow{}
	for rows.Next() {
		var r store.ShardLeaseRow
		var claimed, expires, last sql.NullTime
		err := rows.Scan(
			&r.Purpose,
			&r.Shard,
			&r.Owner,
			&claimed,
			&expires,
			&last,
		)
		if err != nil {
			return nil, err
		}
		if claimed.Valid {
			r.Claimed = claimed.Time
		}
		if expires.Valid {
			r.Expires = expires.Time
		}
		if last.Valid {
			r.LastWorked = last.Time
		}
		all = append(all, r)
	}

	return all, nil
}
