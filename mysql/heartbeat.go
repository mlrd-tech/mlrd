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
	"github.com/mlrd-tech/mlrd/mlog"
)

const hbTableDef = `CREATE TABLE IF NOT EXISTS %s (
  id varchar(500) NOT NULL,
  cs tinyint unsigned NOT NULL DEFAULT 0,
  rs tinyint unsigned NOT NULL DEFAULT 0,
  ws tinyint unsigned NOT NULL DEFAULT 0,
  ro tinyint unsigned NOT NULL DEFAULT 0,
  cr timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  ts timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  PRIMARY KEY (id)
) ENGINE=InnoDB`

type Heartbeat struct {
	tbl         db.Table
	mycnf       db.Node
	db          *sql.DB
	updateQuery string
}

var _ db.HeartbeatStore = &Heartbeat{}

func NewHeartbeat(tbl db.Table, mycnf db.Node) *Heartbeat {
	return &Heartbeat{
		tbl:   db.NewInternalTable("hb", tbl),
		mycnf: mycnf,
	}
}

func (hb *Heartbeat) Init(ctx context.Context, configStep byte, ddl db.DDL) error {
	mlog.Debug(mlog.MIGRATION, hb.tbl.DDB, "Heartbeat.Init")
	if hb.db != nil {
		return nil
	}

	var err error
	hb.db, err = db.ConnectAux(hb.mycnf, hb.tbl.Name)
	if err != nil {
		return err
	}

	_, def := hb.Table()
	if err := createTable(ctx, hb.db, def, hb.tbl, ddl); err != nil {
		return err
	}

	res, err := hb.db.ExecContext(ctx, `INSERT INTO `+hb.tbl.Name+` (id, cs, ro) VALUES (?, ?, 1)`, mlrd.Id, configStep)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil || n != 1 {
		return fmt.Errorf("failed to write first heartbeat (n=%d, err=%v)", n, err)
	}

	hb.updateQuery = `UPDATE ` + hb.tbl.Name + ` SET rs=?, ws=?, ro=?, ts=NOW(3) WHERE id=?`
	return nil
}

func (hb *Heartbeat) Table() (string, string) {
	return hb.tbl.Name, fmt.Sprintf(hbTableDef, hb.tbl.Name)
}

func (hb *Heartbeat) Update(ctx context.Context, runStep, waitStep byte, readOnly bool) error {
	var ro byte
	if readOnly {
		ro = 1
	}
	_, err := hb.db.ExecContext(ctx, hb.updateQuery, runStep, waitStep, ro, mlrd.Id)
	return err
}

func (hb *Heartbeat) All(ctx context.Context) ([]db.HeartbeatRow, error) {
	rows, err := hb.db.QueryContext(ctx, `SELECT id, cs, rs, ws, ro, cr, ts FROM `+hb.tbl.Name)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	all := []db.HeartbeatRow{}
	for rows.Next() {
		m := db.HeartbeatRow{}
		if err := rows.Scan(&m.Id, &m.ConfigStep, &m.RunningStep, &m.WaitingStep, &m.ReadOnly, &m.Created, &m.LastHeartbeat); err != nil {
			return nil, err
		}
		all = append(all, m)
	}
	return all, nil
}

func (hb *Heartbeat) RemoveOne(ctx context.Context, mlrdId string) error {
	_, err := hb.db.ExecContext(ctx, `DELETE FROM `+hb.tbl.Name+` WHERE id=?`, mlrdId)
	return err
}

func (hb *Heartbeat) ReapDead(ctx context.Context, d time.Duration) (int, error) {
	res, err := hb.db.ExecContext(ctx, `DELETE FROM `+hb.tbl.Name+` WHERE ts < NOW() - INTERVAL ? SECOND AND id <> ?`, int(d.Seconds()), mlrd.Id)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), err
}
