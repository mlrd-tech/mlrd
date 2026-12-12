// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package db

import (
	"context"
	"fmt"
	"time"

	"github.com/mlrd-tech/mlrd/ddb"
	merr "github.com/mlrd-tech/mlrd/errors"
)

// PurgeQuery holds parts that Purge uses to build an SQL statement. Column
// must be unquoted (raw value) but Where must be quoted and escaped for SQL.
// Only fields limit (default 100) and Valid are optional.
type PurgeQuery struct {
	Column     KeyColumn
	Where      string
	Limit      uint
	Valid      func(pk, sk, col KeyColumn) bool
	Write      func(context.Context, *ddb.WriteItem) merr.Error
	PrimaryKey *ddb.Index
}

func Purge(ctx context.Context, tbl Table, shard Shard, q PurgeQuery) error {
	if q.Write == nil {
		panic("PurgeQuery.Write nil")
	}

	conn, err := shard.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()

	col := Ident(q.Column.Name)
	q1 := fmt.Sprintf(`SELECT %s, %s FROM %s WHERE %s ORDER BY %s LIMIT ?`,
		tbl.PriCols, col, tbl.Name, q.Where, col)

	limit := q.Limit
	if limit == 0 {
		limit = 100
	}

	for ctx.Err() == nil {
		rows, err := conn.QueryContext(ctx, q1, limit)
		if err != nil {
			return err
		}

		found := [][3]KeyColumn{}
		for rows.Next() {
			r := [3]KeyColumn{
				tbl.Pk.New(),
				tbl.Sk.New(),
				q.Column.New(),
			}
			if err := rows.Scan(&(r[0]), &r[1], &r[2]); err != nil {
				rows.Close()
				return err
			}
			if q.Valid == nil || q.Valid(r[0], r[1], r[2]) {
				found = append(found, r)
			}
		}
		rows.Close()

		if len(found) == 0 {
			return nil
		}

		deleted := 0
		for _, r := range found {
			del := &ddb.WriteItem{
				TableName:                tbl.DDB,
				Key:                      q.PrimaryKey.ToKey(r[0].String(), r[1].String()),
				Type:                     ddb.W_DEL,
				ConditionExpression:      "#a <= :val",
				ExpressionAttributeNames: map[string]string{"#a": q.Column.Name},
				ExpressionAttributeValues: ddb.Item{
					":val": ddb.Value{ddb.N, r[2].String()},
				},
			}
			if err := q.Write(ctx, del); err != nil {
				// Condition check failure is the only error ignored because
				// it could happen that a row TTL is updated (made newer) just
				// before delete, so cond fail is correct behaviour (i.e. don't
				// delete row yet)
				if _, ok := err.(merr.ErrConditionFails); !ok {
					rows.Close()
					return err
				}
			} else {
				deleted += 1
			}
			time.Sleep(20 * time.Millisecond)
		}
		if deleted == 0 {
			return fmt.Errorf("conditional check failed on all %d rows", len(found))
		}

		time.Sleep(200 * time.Millisecond)
	}

	return nil
}
