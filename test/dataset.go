// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package test

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/mlrd-tech/mlrd/ddb"
	"github.com/shopspring/decimal"
)

func GetRow(ds Dataset, attrib string, value string) Row {
	for _, row := range ds.Rows {
		if v, ok := row.Item[attrib]; ok && v.Data.(string) == value {
			return row
		}
	}
	return Row{} // test should fail
}

type Dataset struct {
	TableName string
	Config    string
	PkAttrib  string
	PkCode    ddb.Code
	SkAttrib  string
	SkCode    ddb.Code
	AltSort   []string
	Rows      []Row
}

func (ds Dataset) Key(r Row) ddb.Item {
	item := ddb.Item{ds.PkAttrib: r.Item[ds.PkAttrib]}
	if ds.SkAttrib != "" {
		item[ds.SkAttrib] = r.Item[ds.SkAttrib]
	}
	return item
}

func (ds Dataset) Clone(tr func(*Row) bool) Dataset {
	cp := ds
	cp.Rows = make([]Row, len(ds.Rows))
	for i := range ds.Rows {
		r := ds.Rows[i].Clone()
		if tr != nil {
			if keep := tr(&r); !keep {
				continue
			}
		}
		cp.Rows[i] = r
	}
	return cp
}

func (ds Dataset) Row(pkVal, skVal string) Row {
	for _, row := range ds.Rows {
		if row.Pk == pkVal && (skVal == "" || row.Sk == skVal) {
			return row
		}
	}
	panic(fmt.Sprintln("Dataset.Get no row", pkVal, skVal))
}

func (ds Dataset) Find(attrib, value string) []Row {
	rows := []Row{}
	for _, row := range ds.Rows {
		if v, ok := row.Item[attrib]; ok && v.Data.(string) == value {
			rows = append(rows, row)
		}
	}
	if len(rows) == 0 {
		panic(fmt.Sprintln("Dataset.Find no rows", attrib, value))
	}
	return rows
}

type Row struct {
	Pk   string
	Sk   string
	Item ddb.Item
}

func (r Row) Only(pk, sk string, attribs ...string) Row {
	cp := Row{
		Pk:   r.Item[pk].Data.(string),
		Sk:   r.Item[sk].Data.(string),
		Item: ddb.Item{},
	}
	for _, attrib := range attribs {
		cp.Item[attrib] = r.Item[attrib]
	}
	return cp
}

func (r Row) Clone() Row {
	cp := Row{
		Pk:   r.Pk,
		Sk:   r.Sk,
		Item: ddb.Item{},
	}
	deepCopy(r.Item, cp.Item)
	return cp
}

func deepCopy(src, dst ddb.Item) {
	for k, v := range src {
		switch v.Code {
		case ddb.M:
			subitem := ddb.Item{}
			deepCopy(v.Data.(ddb.Item), subitem)
			dst[k] = ddb.Value{ddb.M, subitem}
		case ddb.L:
			sublist := deepCopyList(v.Data.([]ddb.Value))
			dst[k] = ddb.Value{ddb.L, sublist}
		default:
			dst[k] = v
		}
	}
}

func deepCopyList(src []ddb.Value) []ddb.Value {
	sublist := make([]ddb.Value, len(src))
	for i := range src {
		srcval := src[i]
		var dstval ddb.Value
		switch srcval.Code {
		case ddb.M:
			subitem := ddb.Item{}
			deepCopy(srcval.Data.(ddb.Item), subitem)
			dstval = ddb.Value{ddb.M, subitem}
		case ddb.L:
			sublist := deepCopyList(srcval.Data.([]ddb.Value))
			dstval = ddb.Value{ddb.L, sublist}
		default:
			dstval = srcval
		}
		sublist[i] = dstval
	}
	return sublist
}

type RowSet []Row

func (rs RowSet) Sort() {
	slices.SortFunc(rs, func(a, b Row) int {
		if n := strings.Compare(a.Pk, b.Pk); n != 0 {
			return n
		}
		return cmp.Compare(a.Sk, b.Sk)
	})
}

type SorN struct {
	Code   ddb.Code
	String string
}

func (s *SorN) Scan(src any) error {
	if src == nil {
		return nil
	}
	var ok bool
	b, ok := src.([]byte)
	if !ok {
		return fmt.Errorf("not []byte (string)")
	}
	if s.Code == ddb.N {
		d, err := decimal.NewFromString(string(b))
		if err != nil {
			return err
		}
		s.String = d.String()
	} else {
		s.String = string(b)
	}
	return nil
}
