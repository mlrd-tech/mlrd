// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package ddb

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/mlrd-tech/mlrd/expr"
)

type Path struct {
	jp       string
	prefix   string
	Segments []Segment
}

type Segment struct {
	Value string // attribute name ("a" not "#a")
	List  bool   // is [] after attribute?
	Index int    // list index
}

func (s Segment) Key() string {
	if s.List {
		return "_" + s.Value
	}
	// Quote needed for this pathological case: "a.b[0], #n[1]" and #i=a.b:
	//  .a.b_[0]
	//  .a.b_[1]
	// With quoting:
	//  ."a"."b"_[0]
	//  ."a.b"_[1]
	return "." + strconv.Quote(s.Value)
}

func PathSubset(subset []expr.Token, paths map[string]Path) map[string]Path {
	pss := make(map[string]Path, len(subset))
	for _, t := range subset {
		if t.Is(expr.Comma) {
			continue
		}
		pss[t.Value] = paths[t.Value]
	}
	return pss
}

type node struct {
	nodes map[string]*node
	ends  string // path that ends at this node
	list  bool   // if that ^ path is a list
}

func ValidatePaths(paths map[string]Path) error {
	root := node{
		nodes: map[string]*node{}, // top-level segments
	}

	seen := map[string]bool{}
	for pathName, path := range paths {
		parent := &root
		list := false
		fullPath := path.JSON()
		if seen[fullPath] {
			return fmt.Errorf("duplicate path: %s", pathName)
		}
		for _, s := range path.Segments {
			list = s.List

			// Is "[0]" a real list or a terribly named attribute? Prefixing
			// the value disambiguates the two so it doesn't trick detection.
			key := s.Key()

			// Already seen this segment at this level? E.g. "a" in "a.b, a.c"
			if sub, ok := parent.nodes[key]; ok {
				parent = sub
				continue
			}

			// -- First segment at this level -------------------------------

			// Overlap: x[1] saved before, fail on x[1][0]
			if parent.ends != "" {
				return fmt.Errorf("%s overlaps %s", pathName, parent.ends)
			}

			if parent.nodes != nil {
				// If this segment is a list, other adjacent/sibling segments
				// must be too, i.e. can't have a.x and a[0]
				for adjName, adjNode := range parent.nodes {
					if list != adjNode.list {
						return fmt.Errorf("%s: map/list conflict at segments %s and %s", pathName, s.Value, adjName[1:]) // [1:] strips key prefix
					}
				}
			} else {
				parent.nodes = map[string]*node{} // first child of this parent
			}

			// Add child node to parent then repoint parent to child. If more
			// segments follow, then child becomes a parent; if not, this loop
			// ends with parent pointer on child.
			q := &node{list: list}
			parent.nodes[key] = q
			parent = q
		}

		// -- Path ends at this node ----------------------------------------

		// Invalid prefix: x[1][0] saved before, fail on x[1]
		if len(parent.nodes) != 0 {
			a := slices.Collect(maps.Keys(parent.nodes))
			return fmt.Errorf("%s overlaps %s", pathName, a)
		}

		parent.ends = pathName
		parent.list = list
		seen[fullPath] = true
	}
	return nil
}

func (p *Path) JSON() string {
	if p.jp != "" {
		return p.jp
	}
	p.jp = p.joinSegments(len(p.Segments))
	return p.jp
}

func (p *Path) Prefix() string {
	if p.prefix != "" {
		return p.prefix
	}
	if len(p.Segments) == 1 {
		p.prefix = p.joinSegments(len(p.Segments))
	} else {
		p.prefix = p.joinSegments(len(p.Segments) - 1)
		if p.Segments[len(p.Segments)-1].List {
			p.prefix += ".L"
		} else {
			p.prefix += ".M"
		}
	}
	return p.prefix
}

func (p *Path) joinSegments(last int) string {
	jp := "$." + EscapePath(p.Segments[0].Value)
	for _, s := range p.Segments[1:last] {
		if s.List {
			jp += ".L" + s.Value
		} else {
			jp += ".M." + EscapePath(s.Value)
		}
	}
	return jp
}

func (p Path) Equal(q Path) bool {
	if len(p.Segments) != len(q.Segments) {
		return false
	}
	for i := range p.Segments {
		if p.Segments[i] != q.Segments[i] {
			return false
		}
	}
	return true
}

var reNameLiteral = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_]*$`)

func MustAlias(a string) bool {
	return ReservedWord(a) || !reNameLiteral.MatchString(a)
}

var (
	jsonReplacer = strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	sqlReplacer  = strings.NewReplacer(`\`, `\\`, `'`, `''`)
)

// EscapePath escapes one path segment for JSON and SQL. For JSON, \ and " are
// escaped. Then since a path is used as an SQL string literal like '$.foo',
// \ and ' are escaped. DDB attribute names can contain any characters, so
// all path segments must be quoted and escaped. Additionally, the caller must
// also quote the entire path an SQL string literal (e.g. '$."foo"'); that's
// not done here because the caller might append type codes (e.g. .NS for a
// number set value).
func EscapePath(s string) string {
	return sqlReplacer.Replace(`"` + jsonReplacer.Replace(s) + `"`)
}

func ValidateExpr(tokens []expr.Token, nv NameValue) (map[string]Path, map[string]ListValueMap, error) {
	pm := map[string]Path{}
	lm := map[string]ListValueMap{}
	for _, t := range tokens {
		// All :values must have an entry in ExpressionAttributeValues (nv)
		if t.Type == expr.Value {
			if v := nv.Value(t); v.IsZero() {
				return nil, nil, fmt.Errorf("no value for %s", t.Value)
			}
			continue
		}

		if t.Type != expr.Path {
			continue
		}

		segments, err := parsePath(t.Value, nv, lm)
		if err != nil {
			return nil, nil, fmt.Errorf("invalid path: %s: %s", t.Value, err)
		}
		pm[t.Value] = Path{Segments: segments}
	}

	for k := range lm {
		mapLists(lm[k], 0)
	}

	return pm, lm, nil
}

func parsePath(p string, nv NameValue, lm map[string]ListValueMap) ([]Segment, error) {
	segments := make([]Segment, 0, strings.Count(p, "."))
	var pathId string
	var lvm ListValueMap
	for s := range strings.SplitSeq(p, ".") {
		if s == "" {
			return nil, fmt.Errorf("invalid path literal: %s (use attribute alias)", p)
		}

		// Split "a[1][2]" into attribute segment "a" and list segments "[1]",
		// "[2]". If no list segments, s comes back as a. s/a might be an alias
		// here--it must be if the literal name contains special characters.
		a, lsStrings, lsIndexes, _, err := parseListIndexes(s)
		if err != nil {
			return nil, err
		}
		if a == "" {
			return nil, fmt.Errorf("invalid path literal: %s (use attribute alias)", a)
		}

		// Resolve #a alias to real attribute name
		if a[0] == '#' {
			a = nv.Name(expr.Token{Type: expr.Path, Value: a})
			if a == "" {
				return nil, fmt.Errorf("missing attribute alias: %s", s)
			}
		} else if MustAlias(a) {
			return nil, fmt.Errorf("segment '%s' must be aliased (reserved word or non-alphanumeric characters)", a)
		}

		aseg := Segment{Value: a}
		segments = append(segments, aseg)

		// A list path is a unique path prefix before a list and list of lists.
		// So ".a" for a[0] and a[][], or ".a.b" for a[].b[]". The dots aren't
		// superfluous: ".ab" is a list path for "ab[]", different than this
		// previous example. Here we create list value maps (lvm) for each
		// unique list path, and these lvm are used by Projection.Project and
		// Projection.Prepare, which both use the same list path logic.
		pathId += aseg.Key()

		if lsIndexes == nil {
			continue
		}

		// Is there already an LVM at this path?
		var ok bool
		lvm, ok = lm[pathId]
		if !ok {
			lvm = ListValueMap{}
			lm[pathId] = lvm
		}

		var lastInt bool
		for depth, i := range lsIndexes {
			lseg := Segment{
				Value: lsStrings[depth],
				Index: lsIndexes[depth],
				List:  true,
			}
			segments = append(segments, lseg)
			pathId += lseg.Key()

			lastInt = depth == len(lsIndexes)-1
			lv, ok := lvm[i]
			if !ok {
				lv = &ListValue{}
				lvm[i] = lv
			}

			if !lastInt {
				if lv.Sublist != nil {
					lvm = lv.Sublist
				} else {
					sublist := ListValueMap{}
					lv.Sublist = sublist
					lvm = sublist
				}
			}
		}
		// pathId += b // add all [] to make aa unique for next parts
	}
	return segments, nil
}

func parseListIndexes(s string) (string, []string, []int, string, error) {
	firstIndex := strings.Index(s, "[")
	if firstIndex == -1 {
		return s, nil, nil, "", nil
	}

	if s[len(s)-1] != ']' {
		return "", nil, nil, "", fmt.Errorf("missing closing ]")
	}

	if firstIndex == len(s)-2 {
		return "", nil, nil, "", fmt.Errorf("empty list index")
	}

	intStr := []string{}
	ints := []int{}
	i := firstIndex + 1
	for j := i; i < len(s) && j < len(s); j++ {
		if (s[j] >= '0' && s[j] <= '9') || s[j] == '[' {
			continue
		}
		if s[j] == ']' {
			n, err := strconv.Atoi(s[i:j])
			if err != nil {
				// Atoi returns descriptive error message
				return "", nil, nil, "", err
			}
			ints = append(ints, n)
			intStr = append(intStr, "["+strconv.Itoa(n)+"]") // Iota so "02" -> "2"

			// j at closing ], so j+1 must be next opening [ if not EOF
			if j+1 < len(s) && s[j+1] != '[' {
				return "", nil, nil, "", fmt.Errorf("unexpected character: %s", string(s[j+1]))
			}
			i = j + 2
			j = j + 1
			continue
		}
		return "", nil, nil, "", fmt.Errorf("list index not an integer: %s", s[i:j+1])

	}
	return s[0:firstIndex], intStr, ints, s[firstIndex:], nil
}

// --------------------------------------------------------------------------

type ListValueMap = map[int]*ListValue

// ListValue is one list value and any sublist values like foo[1] or foo[1][2].
type ListValue struct {
	Sublist ListValueMap
	// or
	List  []Value `deep:"-"`
	Index int
}

func deepCopyLists(src map[string]ListValueMap) map[string]ListValueMap {
	if len(src) == 0 {
		return nil
	}
	cp := make(map[string]ListValueMap, len(src))
	for k, srcLVM := range src {
		cp[k] = copyLVM(srcLVM)
		mapLists(cp[k], 0)
	}
	return cp
}

func copyLVM(src ListValueMap) ListValueMap {
	cp := make(ListValueMap, len(src))
	for k, v := range src {
		lv := &ListValue{}
		if v.Sublist != nil {
			lv.Sublist = copyLVM(v.Sublist)
		}
		cp[k] = lv
	}
	return cp
}

func mapLists(lvm ListValueMap, depth int) []Value {
	is := make([]int, 0, len(lvm))
	for li := range lvm {
		is = append(is, li)
	}
	sort.Ints(is)
	la := make([]Value, len(is))
	for i, n := range is {
		lvm[n].Index = i
		lvm[n].List = la
		if lvm[n].Sublist != nil {
			la[i] = Value{Code: QL, Data: mapLists(lvm[n].Sublist, depth+1)}
		}
		// else la[i] remains empty: Value{ZERO,nil} (ddb.Zero)
	}
	return la
}
