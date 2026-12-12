// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package mysql_test

import (
	"context"
	"testing"

	"github.com/mlrd-tech/mlrd/ddb"
	"github.com/mlrd-tech/mlrd/store"
	"github.com/mlrd-tech/mlrd/test"
	"github.com/mlrd-tech/mlrd/test/dataset"
	d "github.com/mlrd-tech/mlrd/test/dataset"
)

func TestMySQL_WriteMany(t *testing.T) {
	h := &test.Harness{
		Test:      t,
		StoreTest: true,
	}
	h.Init(dataset.Albums1)
	h.Load(dataset.Albums1, false, true) // load data

	albums := dataset.Albums1.TableName
	allAlbums := dataset.Albums1.Rows
	s := h.Store(albums)

	//
	// Batch insert/PutItem 3 album rows
	//

	writes := []ddb.BatchWrite{
		{Put: &ddb.BatchWriteItem{Item: allAlbums[0].Item}},
		{Put: &ddb.BatchWriteItem{Item: allAlbums[1].Item}},
		{Put: &ddb.BatchWriteItem{Item: allAlbums[2].Item}},
	}

	redo, err := s.WriteMany(context.TODO(), writes, store.NewParallel(1))
	if err != nil {
		t.Error(err)
	}
	if len(redo) != 0 {
		t.Errorf("got %d redo items, expected 0", len(redo))
	}
	h.AssertTables(albums, nil, allAlbums)

	//
	// Batch delete 2 album rows, leaving 1 in the (sorted) middle: Radio Head
	//

	writes = []ddb.BatchWrite{
		{Delete: &ddb.BatchWriteItem{Key: d.Albums1.Key(allAlbums[0])}},
		{Delete: &ddb.BatchWriteItem{Key: d.Albums1.Key(allAlbums[1])}},
	}

	redo, err = s.WriteMany(context.TODO(), writes, store.NewParallel(1))
	if err != nil {
		t.Error(err)
	}
	if len(redo) != 0 {
		t.Errorf("got %d redo items, expected 0", len(redo))
	}
	h.AssertTables(albums, nil, allAlbums[2:])
}
