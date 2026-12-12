// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package mysql

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/mlrd-tech/mlrd/ddb"
	"github.com/mlrd-tech/mlrd/expr"
	"github.com/mlrd-tech/mlrd/mlog"
)

type conditionExpr struct {
	e      *ddb.Expr
	nv     ddb.NameValue
	idxr   ddb.Indexer
	number string
	sql    []string
	params []any
}

func (cond *conditionExpr) add(sql string, params ...any) error {
	cond.sql = append(cond.sql, sql)
	cond.params = append(cond.params, params...)
	return nil
}

func (cond *conditionExpr) path(t expr.Token, as ddb.Code) (string, ddb.Code) {
	pm := cond.e.Paths[t.Value]

	// Non-scalar paths (M, L, etc.) compare as JSON objects, so like
	// item->foo = {"M": ...}. Note: ->, not ->>, to return the JSON object.
	if !as.IsScalar() {
		return `item->'` + pm.JSON() + `'`, ddb.ZERO
	}

	// Top-level path might be indexed (key attrib). If so, use the SQL
	// column name, not the attrib, because they differ (the col is usually
	// prefix to avoid col/attrib name collisions).
	if len(pm.Segments) == 1 {
		col, code := cond.idxr.Column(cond.nv.Name(t))
		if code != ddb.ZERO {
			return col, code
		}
	}

	jp := pm.JSON() // quoted and escape, safe for use in SQL string
	switch as {
	case ddb.S:
		return `JSON_VALUE(item, '` + jp + `.S' RETURNING CHAR)`, as
	case ddb.B:
		// Non-key B values are stored as base64 strings but they must compare
		// as binary (byte sequence)
		return `FROM_BASE64(JSON_VALUE(item, '` + jp + `.B' RETURNING CHAR))`, as
	case ddb.N:
		return `JSON_VALUE(item, '` + jp + `.N' RETURNING ` + cond.number + `)`, as
	case ddb.BOOL, ddb.NULL:
		// Notice: -> not ->>
		// Value is JSON/SQL literal true or false, which doesn't need unquote
		return `item->'` + jp + `.` + as.String() + `'`, as
	default:
		return "", ddb.ZERO
	}
}

func delim(t expr.Token) bool {
	return t.Type == expr.LogicalAnd ||
		t.Type == expr.LogicalOr ||
		t.Type == expr.LeftParentheses ||
		t.Type == expr.RightParentheses ||
		t.Type == expr.LogicalNot ||
		t.Type == expr.EOF
}

// SQLCondition translates condition, key, and filter expressions to SQL.
func SQLCondition(e *ddb.Expr, nv ddb.NameValue, idxer ddb.Indexer, number string) (string, []any, error) {
	/*
		There are only 4 types of conditions:
			1. binary: x = y, x < y, etc.
			2. x BETWEEN y AND z
			3. x IN (y, ...)
			4. Function: attribute_exists(x), etc.
		The rest of the syntax is logical operands, AND/OR, (), NOT, and
		these are skipped over in steps 1 and 2. Here, step 3, the tokens
		(args) are one condition of one of those 4 types. Furthermore,
		bugs in expr.Parse() notwithstanding, the condition should be
		syntactically correct and complete, i.e. not "x =" (missing right
		operand).
	*/

	if e == nil || len(e.Tokens) < 2 {
		return "", nil, fmt.Errorf("invalid condition expression: nil or less than 2 tokens")
	}
	tokens := e.Tokens
	cond := &conditionExpr{
		e:      e,
		nv:     nv,
		idxr:   idxer,
		number: number,
		sql:    make([]string, 0, len(tokens)),
		params: []any{},
	}

	// Makes loop logic easier because each condition ends with a
	// delineating token. Without this EOF pseudo token, the last cond
	// wouldn't have an end delineating token; we'd have to do special
	// checks like "is it the very last token?", i == len(tokens)-1.
	// But instead, the last cond has range tokens[first:EOF].
	tokens = append(tokens, expr.Token{Type: expr.EOF})

	var first, last int
	var binary, between, in, fun bool
	var t expr.Token
	var nots []int // stack: token index where each open NOT IFNULL( closes
	for first = 0; first < len(tokens); first++ {
		t = tokens[first]

		// 1. Find first token that's not an expression delimiter
		if delim(t) {
			nots = cond.closeNot(nots, first)
			if !t.EOF() {
				cond.sql = append(cond.sql, t.Value)
			}
			if t.Is(expr.LogicalNot) { // see "Logical NOT" in docs/dev.md
				cond.sql = append(cond.sql, "IFNULL(")
				nots = append(nots, notEnd(tokens, first+1))
			}
			continue
		}

		// 2. Find last token that is an expression delimeter
		for last = first + 1; last < len(tokens); last++ {
			t = tokens[last]
			if delim(t) {
				break
			}
			switch t.Type {
			case expr.Between:
				between = true
			case expr.In:
				in = true
			case expr.Equal, expr.NotEqual, expr.Cmp:
				binary = true
			}
		}

		// The other condition types can include functions, so the condition
		// is a function-only expression if it's not the other types and,
		// to be extra safe, the first token is actually a function.
		fun = !binary && !in && !between && tokens[first].Is(expr.Func)

		// 3. Translate, condition expr = tokens[first, last)
		nTokens := last - first
		args := tokens[first:last]
		if nTokens < 2 {
			return "", nil, fmt.Errorf("invalid condition: less than 2 tokens: %s (%d:%d)", args, first, last)
		}

		if binary {
			binary = false // reset
			if err := cond.binaryOp(args); err != nil {
				return "", nil, err
			}
			goto NEXT_CONDITION
		}

		if between {
			between = false // reset
			if err := cond.between(args); err != nil {
				return "", nil, err
			}
			goto NEXT_CONDITION
		}

		if in {
			in = false // reset
			if err := cond.in(args); err != nil {
				return "", nil, err
			}
			goto NEXT_CONDITION
		}

		if fun {
			s, err := cond.funcToSQL(args[0], args[1:])
			if err != nil {
				return "", nil, err
			}
			cond.sql = append(cond.sql, s)
			goto NEXT_CONDITION
		}

		return "", nil, fmt.Errorf("unknown condition: %v", args)

	NEXT_CONDITION:
		// Close NOT if needed, then add delimiter after the condition
		nots = cond.closeNot(nots, last)
		if !tokens[last].EOF() {
			cond.sql = append(cond.sql, tokens[last].Value)
		}
		first = last
	}

	return join(cond.sql, " "), cond.params, nil
}

// notEnd returns the index of the token that ends the NOT operand starting at
// tokens[i]: the first AND or OR not in a group, the ) that closes the group
// enclosing the NOT or EOF. NOT binds tighter than AND and OR, so "NOT a OR b"
// is "(NOT a) OR b". A group is skipped over, so "NOT (a OR b)" ends after the
// group, and so does a wrapped operand like "NOT (size(a)) > :v". Commas don't
// end it: in conditions, they're only in IN lists.
func notEnd(tokens []expr.Token, i int) int { // @AI [dn]
	depth := 0
	for ; i < len(tokens); i++ {
		switch tokens[i].Type {
		case expr.LeftParentheses:
			depth++
		case expr.RightParentheses:
			if depth == 0 {
				return i
			}
			depth--
		case expr.LogicalAnd, expr.LogicalOr:
			if depth == 0 {
				return i
			}
		case expr.EOF:
			return i
		}
	}
	return i
}

// closeNot closes each NOT IFNULL( that ends at token i. Nested NOT end at or
// before the NOT that binds them, so the innermost is on top of the stack.
func (cond *conditionExpr) closeNot(nots []int, i int) []int { // @AI [dn]
	for len(nots) > 0 && nots[len(nots)-1] == i {
		cond.sql = append(cond.sql, ", FALSE)")
		nots = nots[:len(nots)-1]
	}
	return nots
}

var escapeLIKE = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

func (cond *conditionExpr) funcToSQL(tFunc expr.Token, args []expr.Token) (string, error) {
	// First arg of every function (except list_append, which isn't hanlded
	// here) is a path
	pm := cond.e.Paths[args[0].Value]
	jp := pm.JSON()

	switch tFunc.Value {
	case "attribute_exists", "attribute_not_exists":
		var c string
		if len(tFunc.Value) == 20 {
			c = "NOT "
		}
		return c + "JSON_CONTAINS_PATH(item, 'one', '" + jp + "')", nil
	case "attribute_type":
		// The type is given as {"S": "<type>"}, so N is {"S": "N"}. That's
		// why the check for code == S.
		val := cond.nv.Value(args[1])
		if val.Code != ddb.S {
			return "", fmt.Errorf("invalid value code for attribute_type, must be S")
		}
		t := ddb.NewCode(val.Data.(string))
		if t == ddb.ZERO {
			return "", fmt.Errorf("invalid value string for attribute_type, must be a valid data type")
		}
		return "JSON_CONTAINS_PATH(item, 'one', '" + jp + "." + t.String() + "')", nil
	case "begins_with":
		val := cond.nv.Value(args[1])
		switch val.Code {
		case ddb.S:
			cond.params = append(cond.params, escapeLIKE.Replace(val.Data.(string))+"%")
			return "JSON_VALUE(item, '" + jp + ".S' RETURNING CHAR) LIKE ?", nil
		case ddb.B:
			p, b, err := Value(val, "")
			if err != nil {
				return "", err
			}
			cond.params = append(cond.params, b)
			val, _ := cond.path(args[0], val.Code)
			return fmt.Sprintf("LEFT(%s, %d) = %s", val, len(b.([]byte)), p), nil
		default:
			return "", fmt.Errorf("begins_with value not string or binary")
		}
	case "contains": // @AI [dn]
		// What contains matches depends on the value type:
		//   S: S substring, SS member, L element
		//   N: NS member, L element
		//   B: B substring, BS member, L element
		//   Others (L, M, BOOL, NULL, ...): L element
		// The path type isn't known, so the query checks the path type first.
		val := cond.nv.Value(args[1])
		var whenSB string  // CASE...WHEN clause for S or B
		var whenSet string // CASE...WHEN clause for SN, NS, BS
		var valParam, setParam any
		switch val.Code {
		case ddb.S:
			s := val.Data.(string)
			whenSB = "WHEN 'S' THEN JSON_VALUE(item, '" + jp + ".S' RETURNING CHAR) LIKE ?"
			valParam = "%" + escapeLIKE.Replace(s) + "%"
			setParam = s
		case ddb.N:
			setParam = val.Data.(string)
		case ddb.B:
			_, b, err := Value(val, cond.number)
			if err != nil {
				return "", err
			}
			// LOCATE returns the position of the first occurrence of substr
			// in string str. In other words, it's "LIKE %substr%" for binary.
			whenSB = "WHEN 'B' THEN LOCATE(?, FROM_BASE64(JSON_VALUE(item, '" + jp + ".B' RETURNING CHAR))) > 0"
			valParam = b

			// Nomrally B is compared as bytes, but in a set search matching
			// the base64-encoded string works, too
			setParam = base64.StdEncoding.EncodeToString(b.([]byte))
		}
		if valParam != nil {
			cond.params = append(cond.params, valParam)
		}

		// Exact match: JSON_CONTAINS would match [x] to [x, y] and {a} to {a, b}
		valuePair, err := val.MarshalJSON() // {"S":"x"}
		if err != nil {
			return "", err
		}
		cond.params = append(cond.params, string(valuePair))

		if setParam != nil { // SS, NS, BS
			// Sets are stored as JSON objects: {"SS": {"x": 0, ...}}
			m, _ := json.Marshal(setParam)
			cond.params = append(cond.params, `{`+string(m)+`:0}`)
			c := val.Code.String() + "S" // SS, NS, BS
			whenSet = "WHEN '" + c + "' THEN JSON_CONTAINS(item, ?, '" + jp + "." + c + "')"
		}

		return fmt.Sprintf(containsQuery, jp, whenSB, jp, whenSet), nil
	case "size":
		return fmt.Sprintf(sizeQuery, jp, jp, jp, jp), nil
	}

	return "", fmt.Errorf("function %s not allowed in condition expression", tFunc.Value)
}

// typeMismatch adds SQL TRUE for <> (notEqual) else FALSE when the operands
// have different types, e.g. "key = :v" where the key is S and :v is N. DDB
// doesn't return an error; the condition just can't be true (or for <>,
// can't be false). A warning is logged because it's probably a client bug.
func (cond *conditionExpr) typeMismatch(notEqual bool, what string) error { // @AI [dn]
	mlog.Warn(mlog.EXPR, "", "%s type mismatch, comparison is always %t: %s", what, notEqual, cond.e.Expr)
	if notEqual {
		return cond.add(`TRUE /* ` + what + ` type mismatch */`)
	}
	return cond.add(`FALSE /* ` + what + ` type mismatch */`)
}

// binaryOp translates a binary expression, "larg op rarg", like "a = :v".
// Each operand, larg and rarg, can be anything, even two values like ":x=:y".
func (cond *conditionExpr) binaryOp(args []expr.Token) error {
	var o int
	var valCode ddb.Code
	var sizeFunc, notEqual, valMismatch bool
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch a.Type {
		case expr.Value:
			v := cond.nv.Value(a)
			if valCode != ddb.ZERO && valCode != v.Code {
				valMismatch = true // two values, e.g. ":s = :n"
				continue
			}
			valCode = v.Code
		case expr.Equal, expr.Cmp:
			o = i
		case expr.NotEqual:
			o = i
			notEqual = true
		case expr.Func:
			if a.Value != "size" {
				return fmt.Errorf("cannot use function %s in binary operation", a.Value)
			}
			if i+1 > len(args) {
				return fmt.Errorf("invalid condition: no path after size()") // lexer bug
			}
			i += 1 // skip over size arg
			sizeFunc = true
		}
	}
	if valMismatch {
		return cond.typeMismatch(notEqual, "values")
	}
	// size() with value: value must be N, or size() with size() (no value)
	if sizeFunc && valCode != ddb.ZERO && valCode != ddb.N {
		return cond.typeMismatch(notEqual, "size()")
	}

	largs := args[0:o]
	op := args[o]
	rargs := args[o+1:]

	// Special case: path op path
	if largs[0].Is(expr.Path) && rargs[0].Is(expr.Path) {
		path1 := cond.e.Paths[largs[0].Value]
		p1 := path1.JSON()
		path2 := cond.e.Paths[rargs[0].Value]
		p2 := path2.JSON()
		var sql string
		switch {
		case op.Is(expr.Equal):
			// JSON object equality
			sql = fmt.Sprintf("item->'%s' %s item->'%s'", p1, op.Value, p2)
		case op.Is(expr.NotEqual):
			// Not equal <> handled specially: nonexistent paths make expr true
			sql = fmt.Sprintf("IFNULL(item->'%s' %s item->'%s', TRUE)", p1, op.Value, p2)
		default:
			// Dynamic path value comparison
			sql = fmt.Sprintf(pathCmpQuery,
				p1,                                         // type
				p1, cond.number, op.Value, p2, cond.number, // N
				p1, op.Value, p2, // S
				p1, op.Value, p2) // B
		}
		return cond.add(sql)
	}

	s := [2]string{}
	vals := make([]any, 0, 2)
	lr := [][]expr.Token{largs, rargs}
	keyCode := ddb.ZERO
	for n, args := range lr {
		var sval string
		switch args[0].Type {
		case expr.Path:
			sval, keyCode = cond.path(args[0], valCode)
			if keyCode != ddb.ZERO && valCode != ddb.ZERO && keyCode != valCode {
				return cond.typeMismatch(notEqual, "key")
			}
			if sval == "" {
				return fmt.Errorf("invalid path: %s", args[0])
			}
		case expr.Value:
			v := cond.nv.Value(args[0])
			if v.Code.IsScalar() {
				valCode = v.Code
				if keyCode != ddb.ZERO && keyCode != valCode {
					return cond.typeMismatch(notEqual, "key")
				}
				p, r, err := Value(v, cond.number)
				if err != nil {
					return err
				}
				sval = p
				if r != nil {
					vals = append(vals, r)
				}
			} else {
				bytes, err := json.Marshal(v)
				if err != nil {
					return err
				}
				sval += `CAST(? AS JSON)`
				vals = append(vals, string(bytes))
			}
		case expr.Func:
			s, err := cond.funcToSQL(args[0], args[1:])
			if err != nil {
				return err
			}
			sval = s
		default:
			return fmt.Errorf("invalid token with binary operator: %v", args[0])
		}
		s[n] = sval
	}
	if op.Is(expr.NotEqual) {
		return cond.add(
			fmt.Sprintf("COALESCE(%s %s %s, TRUE)", s[0], op.Value, s[1]),
			vals...,
		)
	}

	return cond.add(
		fmt.Sprintf("%s %s %s", s[0], op.Value, s[1]),
		vals...,
	)
}

func (cond *conditionExpr) between(args []expr.Token) error {
	// The BETWEEN condition has 3 args and any of them can be a path,
	// value, or function--anything that yields a value. So we cannot
	// presume the canonical use case of "path BETWEEN :val1 AND :val2".
	// Furthermore, since paths and values can be mixed, need to figure
	// out which value code to use, if any.
	ops := make([]expr.Token, 0, 3)
	codes := make([]ddb.Code, 0, 3)
	allPaths := true
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch a.Type {
		case expr.Between, expr.And:
			continue
		case expr.Path, expr.Value, expr.Func:
			ops = append(ops, a)
			codes = append(codes, cond.operandCode(a))
			if !a.Is(expr.Path) {
				allPaths = false
			}
			if a.Is(expr.Func) {
				i += 1 // skip size() arg
			}
		}
	}

	// DDB seems to return HTTP 400 for only these 3 cases:

	// 1. First operand repeated in bounds (p BETWEEN p AND x)
	if ops[0].Is(expr.Path) {
		path := cond.e.Paths[ops[0].Value]
		for i := range 2 {
			if ops[i+1].Is(expr.Path) {
				b := cond.e.Paths[ops[i+1].Value]
				if path.Equal(b) {
					return fmt.Errorf("path %s cannot be repeated as bounds value", ops[0].Value)
				}
			}
		}
	}

	if allPaths {
		// Special case: pm1 BETWEEN pm2 AND pm3
		//         args:   0       1   2   3   4
		pm1 := cond.e.Paths[args[0].Value]
		p1 := pm1.JSON()
		pm2 := cond.e.Paths[args[2].Value]
		p2 := pm2.JSON()
		pm3 := cond.e.Paths[args[4].Value]
		p3 := pm3.JSON()
		n := cond.number
		return cond.add(
			fmt.Sprintf(betweenQuery,
				p1,                  // type
				p1, n, p2, n, p3, n, // N
				p1, p2, p3, // S
				p1, p2, p3), // B
		)
	}

	// 2. Bound values are known but different different types
	if (ops[1].Is(expr.Value) && ops[2].Is(expr.Value)) &&
		(codes[1] != codes[2]) {
		return fmt.Errorf("path and bounds must be same type")
	}

	// 3. Lower bound > upper bound
	if ops[1].Is(expr.Value) && ops[2].Is(expr.Value) {
		low := cond.nv.Value(ops[1])
		high := cond.nv.Value(ops[2])
		if low.Gt(high) {
			return fmt.Errorf("lower bounds must be >= upper bounds")
		}
	}

	// If any known type codes (val, key, size()) differ, then BETWEEN can't
	// be true, so return SQL FALSE. Also SQL FALSE if any code isn't scalar
	// and comparable, i.e. not N, S, or B.
	codeMismatch := false
	defaultCode := ddb.ZERO
CODE_CHECK:
	for _, c1 := range codes {
		if c1 == ddb.ZERO {
			continue
		}
		if c1 != ddb.N && c1 != ddb.S && c1 != ddb.B {
			codeMismatch = true
			break CODE_CHECK
		}
		defaultCode = c1
		for _, c2 := range codes {
			if c2 != ddb.ZERO && c2 != c1 {
				codeMismatch = true
				break CODE_CHECK
			}
		}
	}
	if codeMismatch {
		return cond.typeMismatch(false, "BETWEEN")
	}

	// All known codes match (e.g. all S, N, or B), so any unknown codes
	// (i.e. non-key attributes) default to the same code. If the attribute
	// value isn't actually that type, SQL result is implicitly false (NULL).
	for i := range codes {
		if codes[i] == ddb.ZERO {
			codes[i] = defaultCode
		}
	}

	// "sval BETWEEN smin AND smax"
	// But each string can be various SQL expressions depending on what
	// the corresponding args are.
	s, vals, err := cond.asValues(args, codes[0])
	if err != nil {
		return err
	}
	return cond.add(
		fmt.Sprintf("%s BETWEEN %s AND %s", s[0], s[1], s[2]),
		vals...,
	)
}

/*
func (cond *conditionExpr) in(args []expr.Token) error {
	// Like a BETWEEN condition, an IN list can contain anything that yields
	// a value: value, path, or funciton. (But only size() yields a value.)
	var c ddb.Code
	for _, a := range args {
		if a.Type != expr.Value {
			continue
		}
		c = cond.nv.Value(a).Code
		break
	}
	s, vals, err := cond.buildList(args[1], args, c)
	if err != nil {
		return err
	}
	sql := fmt.Sprintf("%s IN (%s)", s[0], strings.Join(s[1:], ", "))
	return cond.add(sql, vals...)
}
*/

func (cond *conditionExpr) in(args []expr.Token) error { // @AI [dn]
	// Like a BETWEEN condition, an IN list can contain anything that yields
	// a value: value, path, or function. (But only size() yields a value.)
	k := slices.IndexFunc(args, func(t expr.Token) bool { return t.Is(expr.In) })
	left, list := args[:k], args[k+1:]

	// SQL IN works only if the list is scalar values of the same type
	code := cond.operandCode(left[0])
	sqlIn := left[0].Is(expr.Path)
	for _, a := range list {
		if a.Is(expr.Comma) {
			continue
		}
		c := cond.operandCode(a)
		if !a.Is(expr.Value) || !c.IsScalar() || (code != ddb.ZERO && c != code) {
			sqlIn = false
			break
		}
		code = c
	}
	if sqlIn {
		s, vals, err := cond.asValues(args, code)
		if err != nil {
			return err
		}
		return cond.add(fmt.Sprintf("%s IN (%s)", s[0], strings.Join(s[1:], ", ")), vals...)
	}

	// Else "x IN (a, b)" = "(x = a OR x = b)" because DDB allows different
	// types (only same type and value match), but MySQL compares the list
	// as one type
	lcode := cond.operandCode(left[0])
	eq := expr.Token{Type: expr.Equal, Value: "="}
	n := len(cond.sql)
	for i := 0; i < len(list); i++ {
		if list[i].Is(expr.Comma) {
			continue
		}
		right := list[i : i+1]
		if list[i].Is(expr.Func) { // size(path)
			right = list[i : i+2]
			i++
		}
		if c := cond.operandCode(right[0]); c != ddb.ZERO && lcode != ddb.ZERO && c != lcode {
			continue // different types never match
		}
		if err := cond.binaryOp(slices.Concat(left, []expr.Token{eq}, right)); err != nil {
			return err
		}
	}
	sql := "FALSE"
	if len(cond.sql) > n {
		sql = "(" + strings.Join(cond.sql[n:], " OR ") + ")"
	}
	cond.sql = append(cond.sql[:n], sql)
	return nil
}

// operandCode returns the type of the operand, or ZERO if it's a path that's
// not a key because then its type can be different in every item.
func (cond *conditionExpr) operandCode(t expr.Token) ddb.Code { // @AI [dn]
	switch t.Type {
	case expr.Value:
		return cond.nv.Value(t).Code
	case expr.Func: // size()
		return ddb.N
	}
	pm := cond.e.Paths[t.Value]
	if len(pm.Segments) == 1 {
		_, code := cond.idxr.Column(cond.nv.Name(t))
		return code
	}
	return ddb.ZERO
}

// asValues returns the arguments as SQL values. Therefore, the arguments
// must yield values: values, paths, or size(). It ignores BETWEEN, AND, and
// IN becuase it's used to build valuse for those statements.
func (cond *conditionExpr) asValues(args []expr.Token, c ddb.Code) ([]string, []any, error) {
	s := make([]string, 0, len(args)-1)
	vals := []any{}
	for ai := 0; ai < len(args); ai++ {
		var sval string
		val := args[ai]
		switch val.Type {
		case expr.Path:
			sval, _ = cond.path(val, c)
			if sval == "" {
				return nil, nil, fmt.Errorf("invalid path: %s", val)
			}
		case expr.Value:
			// Value should be scalar, but DDB allows list values that won't
			// (and cannot) match, so the query returns nothing.
			v := cond.nv.Value(val)
			if v.Code.IsScalar() {
				p, r, err := Value(v, cond.number)
				if err != nil {
					return nil, nil, err
				}
				sval = p
				if r != nil {
					vals = append(vals, r)
				}
			} else {
				return nil, nil, fmt.Errorf("non-scalar value in value list: %v", val)
			}
		case expr.Func:
			if val.Value != "size" { // only size() yields a value
				return nil, nil, fmt.Errorf("function not allowed: %s", val.Value)
			}
			na := args[ai+1]
			if na.Type != expr.Path {
				// lexer bug: it should have validated this already
				return nil, nil, fmt.Errorf("invalid size() arg: %v, must be an attribute path", na)
			}
			path := cond.e.Paths[na.Value]
			jp := path.JSON()
			sval = fmt.Sprintf(sizeQuery, jp, jp, jp, jp)
			ai += 1 // func arg
		case expr.Between, expr.And, expr.In, expr.Comma:
			continue // ignore
		default:
			// lexer bug: it should have validated this already
			return nil, nil, fmt.Errorf("invalid arg: %v", val)
		}
		s = append(s, sval)
	}
	return s, vals, nil
}

// ~~ DO NOT USE IF(): IF(JSON_VALUE(item, '%s.B'), ...) is converted to a
// number, which is almost always 0. Must use CASE().
//
// ~~ JSON_VALUE without RETURNING returns VARCHAR(512), and a longer value is
// an error, which returns NULL (NULL ON ERROR). Always use RETURNING CHAR
// (no length) for strings. Its collation is utf8mb4_0900_bin, which matches
// DDB: binary (byte) comparison and NO PAD.

const sizeQuery = `(CASE JSON_VALUE(JSON_KEYS(item, '%s'),'$[0]') WHEN 'S' THEN CHAR_LENGTH(JSON_VALUE(item, '%s.S' RETURNING CHAR)) WHEN 'B' THEN LENGTH(FROM_BASE64(JSON_VALUE(item, '%s.B' RETURNING CHAR))) ELSE JSON_LENGTH(item->'%s.*', '$[0]') END)`

const containsQuery = `(CASE JSON_VALUE(JSON_KEYS(item, '%s'),'$[0]') %s WHEN 'L' THEN JSON_OVERLAPS(item->'%s.L', JSON_ARRAY(CAST(? AS JSON))) %s ELSE FALSE END)`

const betweenQuery = `(CASE JSON_VALUE(JSON_KEYS(item, '%s'),'$[0]') WHEN 'N' THEN JSON_VALUE(item, '%s.N' RETURNING %s) BETWEEN JSON_VALUE(item, '%s.N' RETURNING %s) AND JSON_VALUE(item, '%s.N' RETURNING %s) WHEN 'S' THEN JSON_VALUE(item, '%s.S' RETURNING CHAR) BETWEEN JSON_VALUE(item, '%s.S' RETURNING CHAR) AND JSON_VALUE(item, '%s.S' RETURNING CHAR) WHEN 'B' THEN FROM_BASE64(JSON_VALUE(item, '%s.B' RETURNING CHAR)) BETWEEN FROM_BASE64(JSON_VALUE(item, '%s.B' RETURNING CHAR)) AND FROM_BASE64(JSON_VALUE(item, '%s.B' RETURNING CHAR)) ELSE FALSE END)`

const pathCmpQuery = `(CASE JSON_VALUE(JSON_KEYS(item, '%s'),'$[0]') WHEN 'N' THEN JSON_VALUE(item, '%s.N' RETURNING %s) %s JSON_VALUE(item, '%s.N' RETURNING %s) WHEN 'S' THEN JSON_VALUE(item, '%s.S' RETURNING CHAR) %s JSON_VALUE(item, '%s.S' RETURNING CHAR) WHEN 'B' THEN FROM_BASE64(JSON_VALUE(item, '%s.B' RETURNING CHAR)) %s FROM_BASE64(JSON_VALUE(item, '%s.B' RETURNING CHAR)) ELSE FALSE END)`

func join(elems []string, sep string) string {
	// Copied from Go built-in strings.Join and modified to prevent
	// spaces around "(" and ")", including "IFNULL(" and ", FALSE)"
	n := len(sep) * (len(elems) - 1)
	for _, elem := range elems {
		n += len(elem)
	}
	var b strings.Builder
	b.Grow(n)
	b.WriteString(elems[0])
	i := 1
	for _, s := range elems[1:] {
		if !strings.HasSuffix(elems[i-1], "(") && s != ")" && s != ", FALSE)" {
			b.WriteString(sep)
		}
		b.WriteString(s)
		i += 1
	}
	return b.String()
}
