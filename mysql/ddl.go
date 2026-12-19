// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package mysql

import (
	"context"
	"database/sql"
	"time"

	"github.com/mlrd-tech/mlrd/db"
	"github.com/mlrd-tech/mlrd/mlog"
)

// --------------------------------------------------------------------------

type DDL struct {
	ddl db.Node
	db  *sql.DB
}

var _ db.DDL = &DDL{}

func NewDDL(cfg db.Node) *DDL {
	c := &DDL{
		ddl: cfg,
	}
	return c
}

func (s *DDL) Init(ctx context.Context) error {
	var err error
	s.db, err = db.ConnectAux(s.ddl, "")
	if err != nil {
		return err
	}
	s.db.SetMaxOpenConns(1)
	s.db.SetMaxIdleConns(1)
	s.db.SetConnMaxIdleTime(9 * time.Second)
	return nil
}

func (s *DDL) Exec(ctx context.Context, tbl db.Table, stmt string) error {
	if stmt == "" {
		panic("empty DDL statement")
	}
	conn, err := use(ctx, s.db, tbl.Database())
	if err != nil {
		return err
	}
	defer conn.Close()
	// DDL is safe to log because it contains no data
	mlog.Info(mlog.TABLE, tbl.DDB, "DDL: %s", stmt)
	_, err = conn.ExecContext(ctx, stmt)
	return err
}

func (s *DDL) DropTable(ctx context.Context, tbl db.Table) error {
	conn, err := use(ctx, s.db, tbl.Database())
	if err != nil {
		return err
	}
	defer conn.Close()
	q := "DROP TABLE IF EXISTS " + tbl.Name
	mlog.Warn(mlog.SQL, tbl.DDB, "%s", q)
	_, err = conn.ExecContext(ctx, q)
	return err
}

// use returns a sql.Conn on the given database (USE dbName). The caller must
// quote (and escape) dbName, else this function panics. Standard practice is
// passing tbl.Database() for dbName, where tbl is a db.Table.
func use(ctx context.Context, db *sql.DB, dbName string) (*sql.Conn, error) {
	if len(dbName) < 2 || dbName[0] != '`' {
		panic("dbName not quoted: " + dbName)
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := conn.ExecContext(ctx, "USE "+dbName); err != nil {
		conn.Close()
		return nil, err
	}
	return conn, nil
}
