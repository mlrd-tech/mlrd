// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package mysql

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/mlrd-tech/mlrd/ddb"
	"github.com/mlrd-tech/mlrd/expr"
)

type updateExpr struct {
	e         *ddb.Expr
	nv        ddb.NameValue
	idxer     ddb.Indexer
	number    string // DECIMAL(p,s)
	params    []any
	andPaths  map[string]bool     // path => must exist
	orPaths   []string            // path not exist OR have value code ?
	modified  map[string]struct{} // keyed on path name/alias
	emptySets string              // removes empty sets
}

type Update struct {
	SetSQL       string
	Params       []any
	PathCheckSQL string
	PathsWritten string
}

var ErrNoUpdateExpr = errors.New("no update expression")

func SQLUpdate(e *ddb.Expr, nv ddb.NameValue, idxer ddb.Indexer, snapshot bool, number string) (Update, error) {
	if e == nil {
		return Update{}, ErrNoUpdateExpr
	}
	if len(e.Tokens) < 2 {
		return Update{}, fmt.Errorf("nil or less than 2 tokens")
	}
	tokens := e.Tokens
	upd := &updateExpr{
		e:     e,
		nv:    nv,
		idxer: idxer,
		// sql:      []string{},
		number:   number,
		params:   []any{},
		andPaths: map[string]bool{},
	}

	// Snapshot is true when ReturnValues = UPDATED_OLD/NEW. saveSnapshot
	// fetchs the full item before update, then these methods track and
	// return paths written as a projetion list so Projection.Project can
	// extract only the paths modified to produce a before/after snapshot
	// of the item.
	if snapshot {
		upd.modified = map[string]struct{}{}
	}

	var set, add, del, rm []expr.Token
	for vNo := 0; vNo < len(tokens); {
		// Find next verb
		vNext := vNo + 1
		for ; vNext < len(tokens) && !tokens[vNext].Is(expr.Verb); vNext++ {
			if !tokens[vNext].Is(expr.Path) {
				continue
			}
		}

		// Process current verb + args
		switch strings.ToUpper(tokens[vNo].Value) {
		case "SET":
			set = tokens[vNo+1 : vNext]
		case "ADD":
			add = tokens[vNo+1 : vNext]
		case "DELETE":
			del = tokens[vNo+1 : vNext]
		case "REMOVE":
			rm = tokens[vNo+1 : vNext]
		default:
			return Update{}, fmt.Errorf("invalid update action: %s", tokens[vNo].Value)
		}

		vNo = vNext // next verb
	}

	itemRef := "item"
	var err error

	itemRef, err = upd.set(itemRef, set)
	if err != nil {
		return Update{}, err
	}

	itemRef, err = upd.add(itemRef, add)
	if err != nil {
		return Update{}, err
	}

	itemRef, err = upd.del(itemRef, del)
	if err != nil {
		return Update{}, err
	}

	itemRef, err = upd.remove(itemRef, rm)
	if err != nil {
		return Update{}, err
	}
	setSQL := "item=" + itemRef
	if upd.emptySets != "" {
		setSQL += ", " + upd.emptySets
	}

	// Sort keys for stable unit tests
	pc := make([]string, 0, len(upd.andPaths)+len(upd.orPaths))
	for _, jp := range slices.Sorted(maps.Keys(upd.andPaths)) {
		// JSON_CONTAINS_PATH would be ideal (could check all paths in one
		// call), but on update a bad path needs to cause an _error_,
		// which this JSON_CONTAINS_PATH does not do.
		//
		// ERROR 3966 (22035): No value was found by 'json_value' on the specified path.
		//
		// RETURNING JSON because the default, VARCHAR(512), returns NULL
		// (error) for longer values, which would fail the check.
		c := `JSON_VALUE(item, '` + jp + `' RETURNING JSON ERROR ON EMPTY) IS NOT NULL`
		pc = append(pc, c)
	}
	slices.Sort(upd.orPaths)
	for _, c := range upd.orPaths {
		pc = append(pc, `(`+c+`)`)
	}
	pcSQL := strings.Join(pc, " AND ")

	var pathsWritten string
	if snapshot {
		pathsWritten = strings.Join(slices.Sorted(maps.Keys(upd.modified)), ", ")
	}

	return Update{
		SetSQL:       setSQL,
		Params:       upd.params,
		PathCheckSQL: pcSQL,
		PathsWritten: pathsWritten,
	}, nil
}

// modifies records paths changed for old or new updated ReturnValues.
func (upd *updateExpr) modifies(path expr.Token) {
	if upd.modified != nil {
		// Using raw path value for now, including #aliases, becuase the
		// CSV of paths is run through expr.NewProjectionExpr that'll
		// completely reparse it, which is an inefficient @todo
		upd.modified[path.Value] = struct{}{}
	}
}

// remove translates expression "REMOVE path1[, pathN]".
func (upd *updateExpr) remove(itemRef string, paths []expr.Token) (string, error) {
	if paths == nil {
		return itemRef, nil
	}
	if len(paths) < 1 {
		return "", fmt.Errorf("invalid REMOVE: zero paths") // lexer bug?
	}
	onlyPaths := make([]expr.Token, 0, max(1, len(paths)/2))
	for i := range paths {
		if paths[i].Is(expr.Comma) {
			continue
		}
		onlyPaths = append(onlyPaths, paths[i])

		// Nested paths must exist
		pm := upd.e.Paths[paths[i].Value]
		if len(pm.Segments) > 1 {
			upd.andPaths[pm.Prefix()] = true
		}
	}

	// Sort paths DESC by index, if any. Because DDB update works on OLD item
	// list elements must be removed greatest -> least, e.g. a[9], a[5], a[1].
	// If not, removing a[1] first, first example, shifts all elements down so
	// that a[9] isn't the OLD/original 9th element.
	slices.SortFunc(onlyPaths, func(a, b expr.Token) int {
		aPath := upd.e.Paths[a.Value]
		bPath := upd.e.Paths[b.Value]
		alen := len(aPath.Segments)
		blen := len(bPath.Segments)
		if alen != blen {
			// If paths have different number of segments they might be totally
			// differnet like "a.b.c, q" or they might be related nested lists
			// like "x[0][1], x[2]". Becuase of this latter case, this sort must
			// also be longest first because removing x[2] first would shift
			// elelements releative to x[0][1].
			return cmp.Compare(blen, alen) // b, a = desc by length
		}

		// Paths have same number of segments but that doesn't mean they're
		// prefixes, e.g. a[0] and x.y are both 2 segments. Regardless, sort
		// segment by segment to determine correct order.
		for i := range alen {
			// Both paths have same value at this segment, e.g "a.b" for paths
			// "a.b.c" and "a.b.d"--different only on last segment. So continue
			// to keep sorting by segments to find the diff.
			if aPath.Segments[i].Value == bPath.Segments[i].Value {
				continue
			}

			// If both segments are list, this must be like a[0], a[3]--if not
			// there's a bug ddb.NewUpdate and/or ddb.ValidatePaths that didn't
			// catch overlapping or duplicate paths. Bugs notwithstanding, sort
			// by integer index value--this is where the reverse sorting happens.
			if aPath.Segments[i].List && bPath.Segments[i].List {
				return cmp.Compare(bPath.Segments[i].Index, aPath.Segments[i].Index)
			}

			// Should be that both segments are attributes, e.g. "a.b, a.c"
			// on the 2nd/last segment. Earler validation should have prevented
			// an map/list mismatch like "a.x, a[0]".
			return cmp.Compare(aPath.Segments[i].Value, bPath.Segments[i].Value)
		}

		return 0 // impossible to reach?
	})

	upd.modifies(onlyPaths[0])
	pm := upd.e.Paths[onlyPaths[0].Value]
	q := "JSON_REMOVE(" + itemRef + ", '" + pm.JSON() + "'"
	for _, path := range onlyPaths[1:] {
		if path.Is(expr.Comma) {
			continue
		}
		upd.modifies(path)
		pm := upd.e.Paths[path.Value]
		q += ", '" + pm.JSON() + "'"
	}
	q += ")"
	return q, nil
}

const valPairParam = `CAST(? AS JSON)`

func (upd *updateExpr) set(itemRef string, values []expr.Token) (string, error) {
	if values == nil {
		return itemRef, nil
	}
	if len(values) < 3 { // minimum valid expression: p = a
		return "", fmt.Errorf("SET: %d tokens, must be at least 3", len(values)) // lexer bug?
	}

	/*
		For "SET p = ...", path p will be either:
		 - value pair like {"S":"foo"} _or_
		 - number like "123"
		The latter only for binary expression, "= a + b", so all paths/values
		should be N. The former deals only in value pairs and overwrites the
		data type of p. So the respective assignments are:
		 - p = JSON_OBJECT('N', ...)
		 - p = <value pair result of operands>
		If binary, all paths and values are ".N", else they're just paths:
		 - SET p = if_not_exists(p, if_not_exists(y, :v))
		 - SET p = if_not_exists(p, if_not_exists(d, :n)) + :n
		Former is p, y, and :v (any type code), but latter is p.N, d.N, and
		:n must be type code N. Likewise for the latter, any paths that are
		keys must be N type (as defined by key schema).
	*/

	var set strings.Builder
	set.Grow(255)
	set.WriteString("JSON_SET(" + itemRef)

	binary := false
	castAs := `JSON`
	first, last := -1, -1
	for n := 0; n < len(values); {
		if values[n].Type != expr.Comma {
			if first == last {
				first = n
			} else {
				last = n
			}
			binary = binary || values[n].Is(expr.PlusMinus)
			n += 1
			if n < len(values) {
				continue
			}
			last += 1 // to end of values
		} else {
			last += 1 // to comma
		}

		// Must be path according to DDB grammar
		path := values[first]
		if path.Type != expr.Path {
			return "", fmt.Errorf("SET: got %s, expected a path", path)
		}
		// Must be = according to DDB grammar
		op := values[first+1]
		if op.Type != expr.Equal {
			return "", fmt.Errorf("SET: got %s, expected =", op)
		}

		upd.modifies(path)
		pm := upd.e.Paths[path.Value]
		keyCode := ddb.ZERO

		// If top level, the path (attribute) is created if it doesn't exit,
		// or overwritten if it does exist. If nested, the path prefix must
		// exist, e.g. "SET a.b.c = :v", prefix "a.M.b.M" must exist.
		//
		//   ERROR 3966 (22035):
		//   No value was found by 'json_value' on the specified path.
		if len(pm.Segments) > 1 {
			upd.andPaths[pm.Prefix()] = true
		} else {
			_, keyCode = upd.idxer.Column(upd.nv.Name(path))
		}

		set.WriteString(`, '` + pm.JSON() + `', `)
		var value string
		if binary {
			castAs = upd.number
		} else {
			castAs = `JSON`
		}
		for n := first + 2; n < last; n++ {
			op := values[n]
			switch op.Type {
			case expr.Value:
				val := upd.nv.Value(op)
				if keyCode != ddb.ZERO && val.Code != keyCode {
					return "", fmt.Errorf("SET: key column and value code mismatch: %s != %s", keyCode, val.Code)
				}

				if binary {
					if val.Code != ddb.N {
						return "", fmt.Errorf("SET: value %s type %s, should be N for add/subtract", op.Value, val.Code)
					}
					p, r, err := Value(val, upd.number)
					if err != nil {
						return "", err
					}
					value += p
					upd.params = append(upd.params, r)
				} else {
					value += valPairParam
					bytes, _ := val.MarshalJSON() // `{"S":"foo"}`
					upd.params = append(upd.params, string(bytes))
				}
			case expr.Path:
				if binary {
					value += upd.pathValue(op, ddb.N, castAs)
				} else {
					value += upd.pathValue(op, keyCode, castAs)
				}
			case expr.Func:
				switch strings.ToLower(op.Value) {
				case "if_not_exists":
					s, con, err := upd.ifNotExists(values[n+1:last], castAs, binary, false)
					if err != nil {
						return "", err
					}
					value += s
					n += con
				case "list_append":
					if binary {
						// list_append now allowed in numeric op:
						return "", fmt.Errorf("SET: %s not valid in binary SET action", op.Value)
					}

					// SET d = list_append(v1, v2)
					// Any value must be L
					// Cannot create list, e.g. v1=d, error:
					//   The provided expression refers to an attribute that
					//   does not exist in the item
					// Attribute d is overwritten with L retval of list_append
					s, con, err := upd.listAppend(values[n+1 : last])
					if err != nil {
						return "", err
					}
					value += s
					n += con
				default:
					return "", fmt.Errorf("SET: %s not valid in SET", op.Value)
				}
			case expr.PlusMinus:
				value += " " + op.Value + " "
			case expr.LeftParentheses, expr.RightParentheses:
				value += op.Value
			default:
				return "", fmt.Errorf("SET: invalid operand: %s", op)
			}
		}
		if binary {
			set.WriteString(`JSON_OBJECT('N', CAST(`)
			set.WriteString(value)
			set.WriteString(` AS CHAR))`)
		} else {
			set.WriteString(value)
		}

		binary = false
		first = last
		n = last + 1 // next value after comma
	}
	set.WriteString(")") // close JSON_SET
	return set.String(), nil
}

func (upd *updateExpr) ifNotExists(args []expr.Token, castAs string, number, flatList bool) (string, int, error) {
	pm := upd.e.Paths[args[0].Value]
	path := pm.JSON()
	var pathValue string
	var altValue string
	if number {
		// RETURNING castAs (DECIMAL) else the value is a string, which makes
		// the arithmetic DOUBLE: 0.1 + 0.2 = 0.30000000000000004. ERROR ON
		// ERROR because the default, NULL ON ERROR, for a number that doesn't
		// fit castAs would write {"N": null}.
		pathValue = "JSON_VALUE(item, '" + path + ".N' RETURNING " + castAs + " ERROR ON EMPTY ERROR ON ERROR)"
		altValue = "?"
	} else {
		if flatList {
			pathValue = "item->'" + path + ".L'"
		} else {
			pathValue = "item->'" + path + "'"
		}
		altValue = valPairParam
	}
	consumed := 1 // path

	value := args[1]
	consumed += 1 // value
	switch value.Type {
	case expr.Value:
		if number {
			// Use placeholder p = CAST(? AS DECIMAL), not ?, else the IF()
			// result is a string and the arithmetic is DOUBLE
			p, r, err := Value(upd.nv.Value(value), upd.number)
			if err != nil {
				return "", consumed, err
			}
			altValue = p
			upd.params = append(upd.params, r)
		} else if flatList {
			// Special case: list_append(if_not_exist(L1, :v1), :v2)
			// :v1 needs to be a flat JSON list "[foo,...]" not a DDB value
			// like "{"L":[foo,...]}" because the flat list will be merged
			// with another JSON list (JSON_MERGE_PRESERVE below).
			val := upd.nv.Value(value)
			if val.Code != ddb.L {
				return "", consumed, fmt.Errorf("value %s is not L (list)", value.Value)
			}
			bytes, err := json.Marshal(val.Data)
			if err != nil {
				return "", consumed, fmt.Errorf("cannot marshal %s: %v", value.Value, err)
			}
			upd.params = append(upd.params, string(bytes))
		} else {
			bytes, _ := upd.nv.Value(value).MarshalJSON()
			upd.params = append(upd.params, string(bytes))
		}
	case expr.Path:
		if number {
			altValue = upd.pathValue(value, ddb.N, castAs)
		} else if flatList {
			altValue = upd.pathValue(value, ddb.L, castAs)
		} else {
			altValue = upd.pathValue(value, ddb.ZERO, castAs)
		}
	case expr.Func:
		if len(args) < 3 {
			return "", consumed, fmt.Errorf("ifNotExists: function without args: %s", value) // lexer bug?
		}

		switch strings.ToLower(value.Value) {
		case "if_not_exists":
			s, n, err := upd.ifNotExists(args[2:], castAs, number, flatList)
			if err != nil {
				return "", consumed, err
			}
			altValue = s
			consumed += n
		default:
			return "", consumed, fmt.Errorf("invalid function: %s (only if_not_exists allowed in SET)", value.Value)
		}
	default:
		return "", consumed, fmt.Errorf("if_not_exists: invalid value: %s", value)
	}

	return "IF(JSON_CONTAINS_PATH(item, 'one', '" + path + "'), " + pathValue + ", " + altValue + ")", consumed, nil
}

func (upd *updateExpr) listAppend(args []expr.Token) (string, int, error) {
	vals := make([]string, 0, 2)
	consumed := 0
	for i := 0; i < len(args); {
		arg := args[i]
		switch arg.Type {
		case expr.Value:
			val := upd.nv.Value(arg)
			if val.Code != ddb.L {
				return "", 0, fmt.Errorf("value %s is not L (list)", arg.Value)
			}
			bytes, err := json.Marshal(val.Data)
			if err != nil {
				return "", 0, fmt.Errorf("cannot marshal %s: %v", arg.Value, err)
			}
			upd.params = append(upd.params, string(bytes))
			vals = append(vals, valPairParam)
			i += 1
			consumed += 1
		case expr.Path:
			vals = append(vals, upd.pathValue(arg, ddb.L, ""))
			i += 1
			consumed += 1
		case expr.Func:
			if arg.Value != "if_not_exists" {
				return "", 0, fmt.Errorf("invalid function in list_append: %s", arg.Value)
			}
			s, n, err := upd.ifNotExists(
				args[i+1:],
				"",
				false,
				true,
			)
			if err != nil {
				return "", 0, err
			}
			vals = append(vals, s)
			i += 1 + n // 1=this token + n=however many the func consumed
			consumed += 1 + n
		default:
			return "", 0, fmt.Errorf("invalid operand in list_append: %s", arg.Value)
		}
	}
	return fmt.Sprintf(`JSON_OBJECT('L', JSON_MERGE_PRESERVE(%s, %s))`, vals[0], vals[1]), consumed, nil
}

func (upd *updateExpr) pathValue(t expr.Token, code ddb.Code, castAs string) string {
	pm := upd.e.Paths[t.Value]
	jp := pm.JSON()
	if code != ddb.ZERO {
		jp += `.` + code.String()
	}
	// When a path is used as a value (right operand), the whole path must
	// exist, not just its prefix, which is why jp is saved here but elsewhere
	// it's pm.Prefix()
	upd.andPaths[jp] = true // add to path check
	switch castAs {
	case "":
		// JSON value at jp, e.g. the list (array) of "a.L" for list_append
		return `item->'` + jp + `'`
	case "JSON":
		// Whole attribute value, e.g. {"S":"foo"}. Even if code is set (to
		// check a key attribute type), the value is the whole attribute,
		// not its type field ("foo"), which isn't valid JSON.
		return `item->'` + pm.JSON() + `'`
	default:
		// Number (castAs = DECIMAL) for SET a = b + c. ERROR ON ERROR because
		// the default, NULL ON ERROR, for a number that doesn't fit castAs
		// would write {"N": null}.
		return `JSON_VALUE(item, '` + jp + `' RETURNING ` + castAs + ` ERROR ON ERROR)`
	}
}

func (upd *updateExpr) add(itemRef string, values []expr.Token) (string, error) {
	if values == nil {
		return itemRef, nil
	}
	if len(values) < 2 {
		return "", fmt.Errorf("invalid ADD") // lexer bug?
	}

	q := "JSON_SET(" + itemRef + ", "
	for i := 0; i < len(values); i += 3 {
		// lexer already validated that there 2 two args of type path, value
		path := values[i]
		value := values[i+1]

		// Path must be top-level, else error:
		//   An error occurred (ValidationException) when calling the
		//   UpdateItem operation: The document path provided in the update
		//   expression is invalid for update
		pm := upd.e.Paths[path.Value]
		if len(pm.Segments) > 1 {
			return "", fmt.Errorf("cannot set (ADD) nested path: %s", path.Value)
		}
		upd.modifies(path)
		jp := pm.JSON()

		// If path doesn't exist, ADD will auto-create it with the value
		// So wheras "SET p = p + 1" does _not_ work, "ADD p 1" does.

		val := upd.nv.Value(value)
		switch val.Code {
		case ddb.N:
			// Path must be N, cannot add N to NS
			p, r, err := Value(val, upd.number)
			if err != nil {
				return "", err
			}
			upd.params = append(upd.params, r)
			// Note: DEFAULT 0 (zero literal) doesn't work on Vitess due to
			// some SQL parsing (in vtgate?). '0' works, though.
			q += `'` + jp + `', JSON_OBJECT('N', CAST(JSON_VALUE(item, '` + jp + `.N' RETURNING ` + upd.number + ` DEFAULT '0' ON EMPTY ERROR ON ERROR) + ` + p + ` AS CHAR))`
		case ddb.SS, ddb.NS, ddb.BS:
			c := val.Code.String()
			// Not JSON_VALUE(... RETURNING JSON DEFAULT '{}' ON EMPTY): in an
			// UPDATE because it crasehd MySQL 8.0.42 (signal 11, double free in
			// ~Item_func_json_value) when the DEFAULT is used.
			q += `'` + jp + `', JSON_OBJECT('` + c + `', JSON_MERGE_PATCH(IFNULL(item->'` + jp + `.` + c + `', JSON_OBJECT()), ?))`
			upd.params = append(upd.params, val.Set())
		default:
			// Trying to update an "S" attribute as a set causes an error:
			//   An error occurred (ValidationException) when calling the
			//   UpdateItem operation: An operand in the update expression
			//   has an incorrect data type
			return "", fmt.Errorf("invalid data type: %s", val.Code)
		}

		// Path must _not_ exist (in which case it'll be created) OR exist
		// and be the correct type. If not, it's an error because ADD will
		// _not_ overwrite/recreate an attribute.
		upd.orPaths = append(upd.orPaths, fmt.Sprintf(`NOT JSON_CONTAINS_PATH(item, 'one', '%s') OR JSON_VALUE(item, '%s.%s' RETURNING JSON ERROR ON EMPTY) IS NOT NULL`, jp, jp, val.Code.String()))

		if i+3 < len(values) { // another "#p :v" pair
			q += ", "
		}
	}

	q += ")"
	return q, nil
}

const rmEmptySet = `item=IF(JSON_LENGTH(item, '%s')=0, JSON_REMOVE(item, '%s'), item)`

func (upd *updateExpr) del(itemRef string, values []expr.Token) (string, error) {
	if values == nil {
		return itemRef, nil
	}
	if len(values) < 2 {
		return "", fmt.Errorf("invalid DELETE") // lexer bug?
	}

	// All sets modified must be checked after write and removed if len = 0
	// because DDB doesn't allow empty sets
	setsModified := make([]string, 0, len(values))

	q := "JSON_REMOVE(" + itemRef + ", "
	for i := 0; i < len(values); i += 3 {
		// lexer already validated that there 2 two args of type path, value
		path := values[i]
		value := values[i+1]

		// Path must be top-level (see add func above)
		pm := upd.e.Paths[path.Value]
		if len(pm.Segments) > 1 {
			return "", fmt.Errorf("cannot remove (DELETE) nested path: %s", path.Value)
		}
		upd.modifies(path)

		var c string // value code
		val := upd.nv.Value(value)
		switch val.Code {
		case ddb.SS, ddb.NS, ddb.BS:
			c = val.Code.String()
			rm := make([]string, len(val.Data.(ddb.Set)))
			i := 0
			for k := range val.Data.(ddb.Set) {
				// Quote and escape the whole path+value, including number
				// values becuase a.NS.2 is an invalid path.
				rm[i] = `'` + pm.JSON() + `.` + c + `.` + ddb.EscapePath(k) + `'`
				i++
			}
			q += strings.Join(rm, ",")
		default:
			return "", fmt.Errorf("invalid data type: %s (must be set: NS, SS, BS)", val.Code)
		}

		setsModified = append(setsModified, pm.JSON()+`.`+c)

		if i+3 < len(values) { // another "#p :v" pair
			q += ", "
		}
	}
	q += ")"

	// Build SQL for checking/removing empty sets. DO NOT append to q!
	// The empty set SQL must execute last, so it's append to the final
	// set SQL in SQLUpdate.
	var r strings.Builder
	n := 0
	for _, path := range setsModified {
		n += len(path) * 2
	}
	r.Grow(len(rmEmptySet) * len(setsModified))
	slices.Sort(setsModified)
	for i, path := range setsModified {
		fmt.Fprintf(&r, rmEmptySet, path, path[:len(path)-3])
		if i < len(setsModified)-1 {
			r.WriteString(", ")
		}
	}
	upd.emptySets = r.String()

	return q, nil
}
