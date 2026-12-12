// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"testing"

	"github.com/mlrd-tech/mlrd/test"
	"github.com/mlrd-tech/mlrd/test/dataset"
)

func (s Suite) BatchWriteItem(h *test.Harness) (string, test.F) {
	return test.Name(), func(*testing.T) {
		h.Load(dataset.Albums1, false, false)
		ds := dataset.Albums1
		albums := ds.TableName
		allAlbums := ds.Rows
		w := NewWrites(ds, h.Mode, false) // writes based on mode

		w.Insert(allAlbums...)
		h.BatchWrite(
			albums,
			allAlbums, // puts
			nil,       // deletes
		)
		h.AssertTables(albums, w.ddbRows, w.sqlRows)

		// Delete all items
		h.BatchWrite(
			albums,
			nil,       // puts
			allAlbums, // deletes
		)
		h.AssertTables(
			albums,
			test.EmptyTable, // DDB
			test.EmptyTable, // SQL
		)

		// -- No duplicates -------------------------------------------------

		h.ReturnsError(h.ClientError)
		h.BatchWrite(
			albums,
			allAlbums,                // all rows
			[]test.Row{allAlbums[0]}, // duplicate!
		)

		devices := dataset.Devices
		h.Load(devices, false, false)
		h.ReturnsError(h.ClientError)
		h.BatchWrite(
			devices.TableName,
			devices.Rows,                // all rows
			[]test.Row{devices.Rows[0]}, // duplicate!
		)
	}
}
