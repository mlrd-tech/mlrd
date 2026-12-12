// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package mysql_test

import (
	"testing"

	"github.com/mlrd-tech/mlrd/ddb"
	"github.com/mlrd-tech/mlrd/test"
	"github.com/mlrd-tech/mlrd/test/dataset"
	ds "github.com/mlrd-tech/mlrd/test/dataset"
)

func Test_Delete_Invalid_Key(t *testing.T) {
	h := &test.Harness{
		Test:      t,
		StoreTest: true,
		DataStore: "mysql",
	}
	h.Init(dataset.Albums1)
	h.Load(ds.Albums1, false, true) // load data

	ds := dataset.Albums1
	albums := dataset.Albums1.TableName
	allAlbums := dataset.Albums1.Rows

	h.Load(ds, false, true)
	s := h.Store(albums)

	// Produces no error or result/change. Query does lookup on
	// pk=NULL, which cannot match anything. SQL store shouldn't
	// crash if this happens, but really API shouldn't allow it
	// to happen: handlers check ddb.Index.HasValues() == true.
	item := &ddb.WriteItem{
		TableName: albums,
		Key:       ddb.Item{"foo": ddb.Value{ddb.S, "bar"}},
	}
	got, err := s.DeleteOne(t.Context(), item)
	h.Nil(err, got)
	h.AssertTables(albums, nil, allAlbums)
}
