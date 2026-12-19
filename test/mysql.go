// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package test

import (
	"github.com/mlrd-tech/mlrd/db"
	"github.com/mlrd-tech/mlrd/ff"
)

const (
	MYSQL_USER = "mlrd_test"
	MYSQL_PASS = "mlrd_test"
	MYSQL_HOST = "127.0.0.1:33800"
	MYSQL_DB   = "mlrd_test"
)

func MySQLNode(tableName string) db.Node {
	n := db.Node{
		Type:      db.MYSQL, // must set because test node doesn't autodetect
		Hostname:  MYSQL_HOST,
		Username:  MYSQL_USER,
		Password:  MYSQL_PASS,
		Db:        MYSQL_DB,
		TableName: tableName,
		MaxConn:   3,
		MaxIdle:   3,
	}
	if err := n.Finalize(tableName, ff.Set{ff.SAFE_PASSWORD}); err != nil {
		panic(err.Error())
	}
	return n
}
