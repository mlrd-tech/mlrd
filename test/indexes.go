// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package test

import (
	"log"

	"github.com/mlrd-tech/mlrd/ddb"
)

var GenericPk = &ddb.Index{
	PartitionKey: "S,Id",
}

var GenericNumericPk = &ddb.Index{
	PartitionKey: "N,id",
}

var AlbumsPk = &ddb.Index{
	PartitionKey: "S,Artist",
	SortKey:      "S,Title",
}

var AlbumsYear = &ddb.Index{
	PartitionKey: "N,Year",
}

var AlbumsArtist = &ddb.Index{
	PartitionKey: "S,Artist",
	SortKey:      "N,Year",
	Include:      []string{"Title", "Label"},
}

func init() {
	if err := GenericPk.Parse("", nil); err != nil {
		log.Fatal(err)
	}
	if err := GenericNumericPk.Parse("", nil); err != nil {
		log.Fatal(err)
	}
	if err := AlbumsPk.Parse("", nil); err != nil {
		log.Fatal(err)
	}
	if err := AlbumsYear.Parse("Year", AlbumsPk); err != nil {
		log.Fatal(err)
	}
	if err := AlbumsArtist.Parse("Artist", AlbumsPk); err != nil {
		log.Fatal(err)
	}
}
