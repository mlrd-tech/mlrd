// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"testing"

	"github.com/mlrd-tech/mlrd/test"
	"github.com/mlrd-tech/mlrd/test/dataset"
)

func (s Suite) BatchGetItem(h *test.Harness) (string, test.F) {
	return test.Name(), func(*testing.T) {
		h.Load(dataset.Albums1, false, false) // start with empty table
		albums := dataset.Albums1.TableName
		allAlbums := dataset.Albums1.Rows

		h.BatchWrite(
			albums,
			allAlbums, // puts
			nil,       // deletes
		)

		h.AssertTables(
			albums,
			allAlbums, // DDB
			allAlbums, // SQL
		)

		h.BatchGet(albums, allAlbums)
		h.AssertResult(albums, allAlbums...)
	}
}
