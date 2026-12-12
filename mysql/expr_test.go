// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package mysql_test

import (
	"context"
	"database/sql"
	"slices"
	"testing"

	"github.com/mlrd-tech/mlrd/ddb"
	"github.com/mlrd-tech/mlrd/test"
	"github.com/mlrd-tech/mlrd/test/dataset"
)

func Test_SQL_Injection(t *testing.T) {
	h := &test.Harness{
		Test:      t,
		StoreTest: true,
		DataStore: "mysql",
	}
	h.Init(dataset.Albums1)

	ds := dataset.Albums1
	albums := dataset.Albums1.TableName
	allAlbums := dataset.Albums1.Rows
	s := h.Store(albums)
	testTable, tbl := h.TestTable(albums)

	pathNames := slices.Clone(test.PathNameEscape)
	pathNames = append(pathNames, []string{`a'=0; DROP TABLE ` + testTable + `; --`, ``})
	names := make([]string, len(pathNames))
	for i, p := range pathNames {
		names[i] = p[0]
	}
	for _, p := range pathNames {
		attribNames := map[string]string{"#a": p[0]}

		// Check condition expression
		ins := &ddb.WriteItem{
			TableName:                 albums,
			Item:                      allAlbums[0].Item,
			ConditionExpression:       "#a <> :v",
			ExpressionAttributeNames:  attribNames,
			ExpressionAttributeValues: ddb.Item{":v": ddb.Value{ddb.S, "foo"}},
		}
		h.OK(ins.ParseExpressions("Artist", "Title"))
		h.OK(s.InsertOne(t.Context(), ins))
		h.AssertTables(albums, nil, []test.Row{allAlbums[0]})

		// Check update expression
		row := allAlbums[0].Clone()
		val := ddb.Value{ddb.S, "bar"}
		row.Item[p[0]] = val
		key := ds.Key(row)
		upd := &ddb.WriteItem{
			TableName:                 albums,
			Key:                       key,
			UpdateExpression:          "SET #a = :v",
			ExpressionAttributeNames:  attribNames,
			ExpressionAttributeValues: ddb.Item{":v": val},
		}
		h.OK(upd.ParseExpressions("Artist", "Title"))
		h.OK(s.UpdateOne(t.Context(), upd))
		h.AssertTables(albums, nil, []test.Row{row})

		// Sets
		ss := ddb.NewSet(names...)
		val = ddb.Value{ddb.SS, ss}
		row.Item[p[0]] = val
		upd = &ddb.WriteItem{
			TableName:                 albums,
			Key:                       key,
			UpdateExpression:          "SET #a = :ss",
			ExpressionAttributeNames:  attribNames,
			ExpressionAttributeValues: ddb.Item{":ss": val},
		}
		h.OK(upd.ParseExpressions("Artist", "Title"))
		h.OK(s.UpdateOne(t.Context(), upd))
		h.AssertTables(albums, nil, []test.Row{row})

		// Remove the bad string from the set
		cut := ddb.Value{ddb.SS, ddb.NewSet(p[0])}
		delete(ss, p[0])
		val = ddb.Value{ddb.SS, ss}
		row.Item[p[0]] = val
		upd = &ddb.WriteItem{
			TableName:                 albums,
			Key:                       key,
			UpdateExpression:          "DELETE #a :del",
			ExpressionAttributeNames:  attribNames,
			ExpressionAttributeValues: ddb.Item{":del": cut},
		}
		h.OK(upd.ParseExpressions("Artist", "Title"))
		h.OK(s.UpdateOne(t.Context(), upd))
		h.AssertTables(albums, nil, []test.Row{row})

		// Add bad string back
		add := ddb.Value{ddb.SS, ddb.NewSet(p[0])}
		ss[p[0]] = 0
		val = ddb.Value{ddb.SS, ss}
		row.Item[p[0]] = val
		upd = &ddb.WriteItem{
			TableName:                 albums,
			Key:                       key,
			UpdateExpression:          "ADD #a :add",
			ExpressionAttributeNames:  attribNames,
			ExpressionAttributeValues: ddb.Item{":add": add},
		}
		h.OK(upd.ParseExpressions("Artist", "Title"))
		h.OK(s.UpdateOne(t.Context(), upd))
		h.AssertTables(albums, nil, []test.Row{row})

		// Empty the set
		all := ddb.Value{ddb.SS, ddb.NewSet(names...)}
		delete(row.Item, p[0])
		upd = &ddb.WriteItem{
			TableName:                 albums,
			Key:                       key,
			UpdateExpression:          "DELETE #a :all",
			ExpressionAttributeNames:  attribNames,
			ExpressionAttributeValues: ddb.Item{":all": all},
		}
		h.OK(upd.ParseExpressions("Artist", "Title"))
		h.OK(s.UpdateOne(t.Context(), upd))
		h.AssertTables(albums, nil, []test.Row{row})

		h.TruncateTable(tbl.Name)
	}
}

func tableExists(db *sql.DB, tableName string) bool {
	var n int
	err := db.QueryRowContext(context.Background(), `SELECT 1 FROM "`+tableName+`" LIMIT 0`).Scan(&n)
	return err == nil || err == sql.ErrNoRows
}

func Test_Happy_Table(t *testing.T) {
	// If conditionExpr.path doesn't db.Ident secondary index attributes,
	// then this test fails because dataset.Happy1SQLInjection is injected
	// as a query instead of a quoted/escaped value to the key condition
	h := &test.Harness{
		Test:      t,
		StoreTest: true,
		DataStore: "mysql",
	}
	h.Init(dataset.Happy1)
	table := dataset.Happy1.TableName
	s := h.Store(table)
	testTable, _ := h.TestTable(table)

	if !tableExists(h.DB, testTable) {
		t.Fatal(testTable, "doesn't exist")
	}

	idx := &ddb.Index{
		PartitionKey: "S," + dataset.Happy1SQLInjection,
	}
	h.Nil(idx.Parse("bobby", test.GenericPk))

	q := &ddb.Select{
		TableName:              testTable,
		IndexName:              "bobby",
		KeyConditionExpression: "#k=:v",
		ExpressionAttributeNames: map[string]string{
			"#k": dataset.Happy1SQLInjection,
		},
		ExpressionAttributeValues: ddb.Item{
			":v": {ddb.S, "bye"},
		},
	}
	_, err := q.ParseExpressions(idx) // API calls this before store
	h.Nil(err)
	_, err = s.Select(test.Ctx, q)
	h.Nil(err)

	if !tableExists(h.DB, testTable) {
		t.Fatal(testTable, "dropped due to SQL injection")
	}
}
