// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package ddb

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/mlrd-tech/mlrd/expr"
	"github.com/mlrd-tech/mlrd/mlog"
)

type Projector interface {
	P() (**string, **Projection, **DeferredProjection, *map[string]string)
}

type Projection struct {
	*Expr
	Index   *Index
	sqlCols string
	nPaths  int
	Report  bool
}

const (
	PR_NONE           byte = iota
	PR_MISSING_ATTRIB      // _, ok = item[a] but ok == false
	PR_SRC_NOT_LIST        // a[0] but item[a] isn't a List
	PR_SRC_NOT_MAP         // a.b but item[a] isn't a Map in src
	PR_DST_NOT_MAP         // a.b but item[a] isn't a Map in dst
	PR_LIST_OOB            // a[5] but len(item[a]) < 5
	PR_NO_LIST_MAP
)

type ProjectionReport struct { // betteralign:ignore
	Code   byte
	Detail string
}

// Prepare item for SQL store to scan values into projected attributes.
// Returns SELECT column clause and corresponding ValueScanner values that
// scan into those columns.
//
// CRITICAL: The SQL store for the table must call Prepare for all Projection
// before first use! Prepare writes the SQL column list (first return value)
// only once but does not guard it--it's not thread-safe.
func (p *Projection) Prepare(item Item, idxr Indexer) (string, []ValueScanner, error) {
	paths := p.Paths
	lm := deepCopyLists(p.Lists)

	// The SQL column list string (first return value) only needs to be built
	// once because it doesn't change--same projected attributes, same SQL col
	// list. So cols != nil = 1st call; cols == nil = 2nd+ calls.
	var cols []string
	var colsLen int
	if p.sqlCols == "" { // first call, build SQL col list
		// Projections are CSV: "a, b, c.d". Count number of paths because
		// it's 1 path to 1 target and (maybe) 1 col.
		n := 0
		for i := range p.Tokens {
			if p.Tokens[i].Is(expr.Path) {
				n += 1
			}
		}
		cols = make([]string, n)
		p.nPaths = n
	}

	// Every path is its own sql.Scanner target (ValueScanner implements).
	// Targets are created on every call: new projection/query, new targets.
	targets := make([]ValueScanner, p.nPaths) // one value per path

	pathNo := 0
	for _, t := range p.Tokens {
		if t.Is(expr.Comma) {
			continue
		}
		path := paths[t.Value]
		pseg := path.Segments
		la := "" // last attribute
		jp := la // JSON path
		pathId := ""
		itemPtr := &item
		vs := ValueScanner{
			p: itemPtr,
			A: la,
		}
		var dstList *ListValue
		last := len(pseg) - 1

		for i := 0; i < len(pseg); i++ {
			segment := pseg[i]
			if segment.List {
				lvm, ok := lm[pathId]
				if !ok {
					return "", nil, fmt.Errorf("no list value map for %s", pathId)
				}

				// Attach head (depth=0) pre-created list to dst if not
				// already done by a previous path (i.e. dst doesn't have
				// the list attrib)
				if _, ok := (*itemPtr)[la]; !ok {
					(*itemPtr)[la] = Value{Code: QL, Data: lvm[segment.Index].List}
				}

				// Descend into sublists, if any
				for ; i < len(pseg) && pseg[i].List; i++ {
					if cols != nil {
						jp += `.L` + pseg[i].Value // "[1]"
					}
					pathId += pseg[i].Key()

					// Index into dst list
					dstList = lvm[pseg[i].Index]
					if dstList.Sublist != nil {
						lvm = dstList.Sublist
					}
				}

				// Set attribute, or leave list ptr for next segment
				if i >= len(pseg) {
					vs.list = dstList.List
					vs.I = dstList.Index
				} else {
					i -= 1 // back up; next segment is an attribute
				}

				continue
			}

			// Attribute. If not first, descend into the map that contains
			// it: the value of the previous attribute (a.b) or the list
			// element (a[0].b).
			if i > 0 {
				if dstList != nil {
					if v := dstList.List[dstList.Index]; v.Code != ZERO {
						sameItem, ok := v.Data.(Item)
						if !ok {
							return "", nil, fmt.Errorf("unexpected data type at token %s segement %s index %d: %T, expected map", t, segment.Value, dstList.Index, v.Data)
						}
						itemPtr = &sameItem
					} else {
						newItem := Item{}
						(dstList.List)[dstList.Index] = Value{Code: QM, Data: newItem}
						itemPtr = &newItem
					}
					dstList = nil
				} else {
					if p, ok := (*itemPtr)[la]; ok {
						m, ok := p.Data.(Item)
						if !ok {
							return "", nil, fmt.Errorf("%s.%s is not a map: %T", la, segment.Value, p.Data)
						}
						itemPtr = &m
					} else {
						nextItem := Item{}
						(*itemPtr)[la] = Value{Code: QM, Data: nextItem}
						itemPtr = &nextItem
					}
				}
				if cols != nil {
					jp += ".M."
				}
			}

			la = segment.Value
			pathId += segment.Key()
			if cols != nil {
				jp += EscapePath(la)
			}

			if i == last {
				vs.p = itemPtr
				vs.A = la

				// The first attrib might be an index attrib/key column.
				// Only the first because index attrib must be top-level.
				if i == 0 {
					if col, code := idxr.Column(la); code != ZERO {
						if cols != nil {
							cols[pathNo] = col // key col
							colsLen += len(col)
						}
						vs.Code = code
					}
				}
			}
		} // segments

		if cols != nil && cols[pathNo] == "" { // non-key col
			cols[pathNo] = `item->'$.` + jp + `'`
			colsLen += len(cols[pathNo])
		}
		targets[pathNo] = vs
		pathNo += 1
	} // paths

	// Build SQL SELECT column list of JSON path values on 1st call
	if cols != nil {
		sb := &strings.Builder{}
		sb.Grow(colsLen + (5 * len(cols)) - 2)
		sb.WriteString(cols[0] + ` v0`)
		for i := 1; i < len(cols); i++ {
			sb.WriteString(`, ` + cols[i] + ` v` + strconv.Itoa(i))
		}
		p.sqlCols = sb.String()
	}

	return p.sqlCols, targets, nil
}

// Project projected attributes from src into dst. The src item should be a
// complete item (all attributes), usually due to a backfill deferred
// projection. The src item is backfilled into the SQL store. Only projected
// attributes are copied into the dst item, which is returned to the client.
func (p *Projection) Project(src, dst Item) []ProjectionReport {
	report := p.Report
	var pr []ProjectionReport
PATH:
	for _, t := range p.Tokens { // expr.Path
		path := p.Paths[t.Value]
		pseg := path.Segments
		// lm := deepCopyLists(p.Lists) @todo
		lm := p.Lists
		srcPtr := src
		dstPtr := dst
		last := len(pseg) - 1
		la := "" // last attribute

		var srcL []Value
		var srcVal Value
		var dstList *ListValue
		var pathId string
		var ok bool

		for i := 0; i < len(pseg); i++ {
			segment := pseg[i]
			if segment.List { // a[], sublists below
				lvm, ok := lm[pathId]
				if !ok {
					mlog.Warn(mlog.EXPR, "", "no list map for %s", pathId)
					if report {
						pr = append(pr, ProjectionReport{PR_NO_LIST_MAP, fmt.Sprintf("no list map for %s", pathId)})
					}
					continue PATH
				}

				// Is src a list at this path?
				if srcL, ok = srcPtr[la].Data.([]Value); !ok {
					mlog.Warn(mlog.EXPR, "", "%s.%s is not a list", la, segment.Value)
					if report {
						pr = append(pr, ProjectionReport{PR_SRC_NOT_LIST, fmt.Sprintf("%s is not a list", la)})
					}
					continue PATH
				}

				// Attach head (depth=0) of pre-created list to dst if not
				// already done by a previous path (i.e. dst doesn't have the
				// list attrib)
				if _, ok := dstPtr[la]; !ok {
					dstPtr[la] = Value{Code: QL, Data: lvm[segment.Index].List}
				}

				// Descend into sublists, if any
				for ; i < len(pseg) && pseg[i].List; i++ {
					li := pseg[i].Index // list index
					pathId += pseg[i].Key()
					dstList = lvm[li]

					// Index into src list
					if li > len(srcL)-1 {
						if report {
							pr = append(pr, ProjectionReport{PR_LIST_OOB, fmt.Sprintf("%s: %s: [%d] > src list len %d-1", t.Value, pathId, li, len(srcL))})
						}
						continue PATH
					}
					srcVal = srcL[li]

					// Sublist? Point lvm and srcL to next list
					if dstList.Sublist != nil {
						lvm = dstList.Sublist
						srcL, ok = srcVal.Data.([]Value)
						if !ok {
							mlog.Warn(mlog.EXPR, "", "%s.%s is not a sublist", la, segment.Value)
							if report {
								pr = append(pr, ProjectionReport{PR_SRC_NOT_LIST, fmt.Sprintf("%s is not a sublist", la)})
							}
							continue PATH
						}
					}
				}

				// Set attribute, or leave list ptr for next segment
				if i >= len(pseg) {
					(dstList.List)[dstList.Index] = srcVal
				} else {
					i -= 1 // back up; next segment is an attribute
				}

				continue
			} // list

			// -- Attribute -------------------------------------------------

			// If not first, descend into the map that contains it: the value
			// of the previous attribute (a.b) or the list element (a[0].b)
			if i > 0 {
				if dstList != nil { // a[].b
					if v := dstList.List[dstList.Index]; v.Code != ZERO {
						sameItem, ok := v.Data.(Item)
						if !ok {
							msg := fmt.Sprintf("dst %s[%d].%s is not a map", la, dstList.Index, segment.Value)
							mlog.Warn(mlog.EXPR, "", "%s", msg)
							if report {
								pr = append(pr, ProjectionReport{PR_DST_NOT_MAP, msg})
							}
							continue PATH
						}
						dstPtr = sameItem
					} else {
						newItem := Item{}
						(dstList.List)[dstList.Index] = Value{Code: QM, Data: newItem}
						dstPtr = newItem
					}
					srcPtr, ok = srcVal.Data.(Item)
					if !ok {
						msg := fmt.Sprintf("src %s[%d].%s is not a map", la, dstList.Index, segment.Value)
						mlog.Warn(mlog.EXPR, "", "%s", msg)
						if report {
							pr = append(pr, ProjectionReport{PR_SRC_NOT_MAP, msg})
						}
						continue PATH
					}
					dstList = nil
				} else { // a.b
					if p, ok := dstPtr[la]; ok { // Map at b exist
						dstPtr, ok = p.Data.(Item)
						if !ok {
							msg := fmt.Sprintf("dst %s.%s is not a map", la, segment.Value)
							mlog.Warn(mlog.EXPR, "", "%s", msg)
							if report {
								pr = append(pr, ProjectionReport{PR_DST_NOT_MAP, msg})
							}
							continue PATH
						}
					} else { // create Map, add b
						nextItem := Item{}
						dstPtr[la] = Value{Code: QM, Data: nextItem}
						dstPtr = nextItem
					}
					srcPtr, ok = srcPtr[la].Data.(Item)
					if !ok {
						msg := fmt.Sprintf("src %s.%s is not a map", la, segment.Value)
						mlog.Warn(mlog.EXPR, "", "%s", msg)
						if report {
							pr = append(pr, ProjectionReport{PR_SRC_NOT_MAP, msg})
						}
						continue PATH
					}
				}
			}

			a := segment.Value
			pathId += segment.Key()
			if _, ok := srcPtr[a]; !ok {
				if report {
					pr = append(pr, ProjectionReport{PR_MISSING_ATTRIB, fmt.Sprintf("no attribute %s at %s", a, pathId)})
				}
				continue PATH // path not in source, ignore
			}
			la = a
			if i == last {
				dstPtr[a] = srcPtr[a] // path ends on attrib, assign value
			}
		}
	}

	dst.Prune()
	return pr
}
