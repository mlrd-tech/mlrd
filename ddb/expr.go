// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package ddb

import (
	"errors"
	"fmt"
	"strings"

	"github.com/mlrd-tech/mlrd/expr"
)

type NameValue interface {
	// Name returns the real path name. If "a" then "a", but if "#a" (an alias)
	// then the real path name from ExpressionAttributeNames.
	Name(expr.Token) string
	Value(expr.Token) Value
}

func RealName(t expr.Token, names map[string]string) string {
	if t.Value[0] != '#' {
		return t.Value
	}
	return names[t.Value]
}

func RealValue(t expr.Token, values Item) Value {
	return values[t.Value]
}

// Expr represents all types of expressions: condition, key condition, update,
// projection, and filter. Each of those has its own "New..." function that
// initializes the underlying Expr and validates the expression tokens. And
// all those functions call Expr.parse, which is required.
type Expr struct {
	Paths  map[string]Path         // keyed on expr.Token.Value: a or #a
	Lists  map[string]ListValueMap `deep:"-"`
	Expr   string
	Tokens []expr.Token
	Legacy bool
}

func (e *Expr) parse(nv NameValue, projection bool, valid validateFunc) (*Expr, error) {
	var err error
	if projection {
		e.Tokens, err = expr.LexProjection(e.Expr)
	} else {
		e.Tokens, err = expr.Lex(e.Expr)
	}
	if err != nil {
		return nil, err
	}

	if valid != nil {
		for _, t := range e.Tokens {
			if err := valid(t); err != nil {
				return nil, err
			}
		}
	}

	e.Paths, e.Lists, err = ValidateExpr(e.Tokens, nv)
	if err != nil {
		return nil, err
	}

	return e, nil
}

type Condition struct {
	*Expr
	RowExists    bool // condition has attribute_exists(pk)
	RowNotExists bool // condition has attribute_not_exists(pk)
	Other        bool // condition has other predicates
}

const (
	ex = `attribute_exists`
	ne = `attribute_not_exists`
)

func NewCondition(estr string, lc LegacyCond, nv NameValue, pk, sk string) (*Condition, error) {
	// This can be TRUE:
	//   attribute_exists(pk) OR na <> :zero
	// Problem is second condition: it's true on a non-existent item because
	// it's evaluated against an empty item, {}, and na is not zero in {};
	// the na attribute doesn't even exist. In SQL this would be NULL, but DDB
	// doesn't work that way. One might think "no predicates are true against
	// a non-existent item", but this proves otherwise.
	//
	// This loop looks for attribute_exists and attribute_not_exists on the
	// partition (and sort) key and other conditions. SQL stores use this to
	// determine if queries can take the fast path: a single query rather than
	// trx<MEWL, condition check, query>.
	cond := &Condition{}
	var f expr.Token
	validate := func(t expr.Token) error {
		// Fast forward to attribute_exists or attribute_not_exists
		if t.Is(expr.Func) && (t.Value == ex || t.Value == ne) {
			f = t
			return nil
		}

		if f.Value != "" && t.Is(expr.Path) {
			attrib := nv.Name(t)
			if attrib == pk || attrib == sk {
				if f.Value == ex {
					cond.RowExists = true
				} else {
					cond.RowNotExists = true
				}
			} else {
				cond.Other = true
			}
			f.Value = ""
			return nil
		}

		// Clamp cond.Other to true, i.e. once true always true; but if
		// it's false, try to make it true (i.e. find other conditions)
		cond.Other = cond.Other || !(t.Is(expr.LogicalAnd) || t.Is(expr.LogicalOr) || t.Is(expr.LeftParentheses) || t.Is(expr.RightParentheses))
		return nil
	}

	var err error
	cond.Expr, err = newCond(estr, lc, nv, validate)
	if err != nil {
		return nil, err
	}
	if cond.Expr == nil {
		return nil, nil
	}
	return cond, nil
}

func NewUpdate(estr string, lu LegacyUpdate, nv NameValue, pk, sk string) (*Expr, error) {
	if estr == "" && len(lu.Actions) == 0 {
		return nil, nil
	}
	if estr != "" && len(lu.Actions) > 0 {
		return nil, errors.New("expression and legacy parameters are mutually exclusive; use only expression")
	}

	e := &Expr{}
	if estr != "" {
		e.Expr = estr
	} else {
		e.Legacy = true
		s, err := lu.Translate()
		if err != nil {
			return nil, fmt.Errorf("legacy translation error: %v", err)
		}
		e.Expr = s
	}

	// Two 2 of 4 validations while parsing the update expr tokens.
	var prev expr.Token
	verbs := map[string]bool{}
	paths := make([]expr.Token, 0, 4)
	validate := func(t expr.Token) error {
		// 1. Left operand paths always follow an update verb or comma.
		// Collect these because the primary key attribs can't be updated
		// and dupes aren't allowed (e.g. can't REMOVE a SET a = :v), which
		// is checked below.
		if t.Is(expr.Path) && (prev.Is(expr.Verb) || prev.Is(expr.Comma)) {
			attrib := nv.Name(t)
			if attrib == pk || attrib == sk {
				return fmt.Errorf("cannot update primary key attribute %s (primary key values are immutable)", attrib)
			}
			paths = append(paths, t)
		} else if t.Is(expr.Verb) {
			// 2. Only 1 verb per expression (e.g. can't REMOVE a REMOVE b)
			v := strings.ToUpper(t.Value)
			if _, ok := verbs[v]; ok {
				return fmt.Errorf("duplicate %s update", v)
			}
			verbs[v] = true
		}
		prev = t
		return nil
	}
	expr, err := e.parse(nv, false, validate)
	if err != nil {
		return nil, err
	}

	// Validations 3 and 4
	if err := validPaths(paths, expr.Paths); err != nil {
		return nil, err
	}

	// Bugs notwithstanding, this should be syntactically valid update expr
	return expr, nil
}

func NewProjection(p *string, attribs []string, nv NameValue) (*Projection, *LegacyAttributes, error) {
	if p == nil && len(attribs) == 0 {
		return nil, nil, nil // no projection expression
	}

	// Either the projection expression is set OR the legacy param is used
	if p != nil && attribs != nil {
		return nil, nil, fmt.Errorf("AttributesToGet and ProjectionExpression are set but are mutually exclusive")
	}

	e := &Expr{}
	var lt *LegacyAttributes // legacy translation
	if p != nil {
		e.Expr = *p
	} else {
		lt = &LegacyAttributes{
			P:     new(string),
			Names: map[string]string{},
		}
		if err := ToProjectionExpression(attribs, lt.P, lt.Names); err != nil {
			return nil, nil, err
		}
		// DDB doesn't allow empty alias maps, so nil again if not used
		if len(lt.Names) == 0 {
			lt.Names = nil
		}
		e.Expr = *lt.P
		nv = lt
	}

	paths := make([]expr.Token, 0, len(e.Tokens)/2)
	validate := func(t expr.Token) error {
		switch t.Type {
		case expr.Path:
			paths = append(paths, t)
		case expr.Comma:
			// ok but ignore
		default:
			return fmt.Errorf("invalid token in projection expression: %s", t)
		}
		return nil
	}
	_, err := e.parse(nv, true, validate)
	if err != nil {
		return nil, nil, err
	}
	if len(paths) == 0 {
		return nil, nil, fmt.Errorf("projection expression has no paths")
	}

	if err := validPaths(paths, e.Paths); err != nil {
		return nil, nil, err
	}

	return &Projection{Expr: e}, lt, nil
}

func NewKeyCondition(estr string, idx *Index, lc LegacyCond, nv NameValue) (*Expr, error) {
	skip := 0
	valid := func(t expr.Token) error {
		if skip > 0 {
			skip -= 1
			return nil
		}
		switch t.Type {
		case expr.Path:
			// Alias can't have "." (only a-zA-Z0-9_ allowed), so any dot must
			// be a nested path. This doesn't prevent a key on #a -> "a.b".
			if strings.Contains(t.Value, ".") {
				return fmt.Errorf("cannot have conditions on nested attributes: %s", t.Value)
			}
			attrib := nv.Name(t) // #a -> attribName
			if attrib == idx.PkName || attrib == idx.SkName {
				return nil
			}
			return fmt.Errorf("non-key attribute: %s", attrib)
		case expr.Func:
			if strings.ToLower(t.Value) != "begins_with" {
				return fmt.Errorf("function %s not allowed", t.Value)
			}
		case expr.LogicalOr, expr.LogicalNot, expr.Verb, expr.PlusMinus, expr.NotEqual:
			return fmt.Errorf("%s (%s) not allowed", t.Value, t.Type)
		case expr.Between:
			skip = 3 // b AND c
		}
		return nil
	}
	e, err := newCond(estr, lc, nv, valid)
	if err != nil {
		return nil, err
	}
	if e == nil {
		return nil, nil
	}
	if err := validateKeyCond(e, nv, idx); err != nil {
		return nil, fmt.Errorf("invalid key condition: %s", err)
	}
	return e, nil
}

func validateKeyCond(e *Expr, nv NameValue, idx *Index) error {
	// Must be one of:
	//   pk = val
	//   pk = val AND sk <cmp> :val
	//   pk = val AND begins_with(sk, :val)
	//   pk = val AND sk BETWEEN a AND b
	tokens := e.Tokens
	if len(tokens) < 3 {
		return fmt.Errorf("need at least 3 tokens")
	}

	// Remove parentheses (). There shouldn't be any, so presume there isn't
	// and just check; don't copy unless needed. This just makes the main for
	// loop easier: it can iterate over every 3 tokens instead of dealing with
	// what could be any number of parentheses.
	np := 0
	for _, t := range tokens {
		if t.Type == expr.LeftParentheses || t.Type == expr.RightParentheses {
			np += 1
		}
	}
	if np > 0 {
		withoutParens := make([]expr.Token, len(tokens)-np)
		i := 0
		for _, t := range tokens {
			if t.Type == expr.LeftParentheses || t.Type == expr.RightParentheses {
				continue
			}
			withoutParens[i] = t
			i++
		}
		tokens = withoutParens
	}

	var attrib, cmp string
	var val1, val2 expr.Token
	var havePk, haveSk, between bool
	for i := 0; i < len(tokens); i++ {
		t := tokens[i]
		switch t.Type {
		case expr.Path:
			attrib = nv.Name(t)
		case expr.Value:
			if val1.Empty() {
				val1 = t
			} else if val2.Empty() {
				val2 = t
			} else {
				return fmt.Errorf("unexpected 3rd value: %s", t.Value)
			}
		case expr.Equal, expr.Cmp, expr.Func:
			cmp = t.Value
		case expr.Between:
			cmp = t.Value
			between = true
		case expr.And:
			// ignore
		case expr.LogicalAnd:
			attrib = ""
			cmp = ""
			val1 = expr.Token{}
			val2 = expr.Token{}
			between = false
		default:
			return fmt.Errorf("unexpected token: %s", t)
		}

		if attrib == "" || cmp == "" || val1.Empty() || (between && val2.Empty()) {
			continue
		}

		switch attrib {
		case idx.PkName:
			if havePk {
				return fmt.Errorf("partition key set more than once")
			}
			havePk = true
			val := nv.Value(val1)
			if val.Code != idx.PkCode {
				return fmt.Errorf("key-value type mismatch: key %s %s, value %s %s", idx.PkName, idx.PkCode, val1.Value, val.Code)
			}
			if cmp != "=" {
				return fmt.Errorf("invalid partition key comparison: %s, must be =", cmp)
			}
		case idx.SkName:
			if haveSk {
				return fmt.Errorf("sort key set more than once")
			}
			haveSk = true
			if val1.Is(expr.Value) {
				val := nv.Value(val1)
				if val.Code != idx.SkCode {
					return fmt.Errorf("key-value type mismatch: key %s %s, value %s %s", idx.SkName, idx.SkCode, val1.Value, val.Code)
				}
			}
			if !val2.Empty() && val2.Is(expr.Value) {
				val := nv.Value(val2)
				if val.Code != idx.SkCode {
					return fmt.Errorf("key-value type mismatch: key %s %s, value %s %s", idx.SkName, idx.SkCode, val1.Value, val.Code)
				}
			}
		default:
			return fmt.Errorf("unexpected non-key attribute: %s", attrib)
		}

	}

	// @todo The val must be a value (:v), not an attrib, else the error is:
	//   Invalid condition in KeyConditionExpression: Multiple attribute names
	//   used in one condition
	// Something like "Artist=:a AND Title=Artist" (i.e. self-titled album)
	// does not work.

	return nil // valid
}

func NewFilter(expr string, lc LegacyCond, nv NameValue) (*Expr, error) {
	return newCond(expr, lc, nv, nil)
}

type validateFunc func(t expr.Token) error

// newCond initializes condition, key condition, and filter expressions.
func newCond(expr string, lc LegacyCond, nv NameValue, valid validateFunc) (*Expr, error) {
	if expr == "" && len(lc.Expected) == 0 {
		return nil, nil
	}
	if expr != "" && len(lc.Expected) > 0 {
		return nil, errors.New("expression and legacy parameters are mutually exclusive; use only expression")
	}

	e := &Expr{}
	if expr != "" {
		e.Expr = expr
	} else {
		e.Legacy = true
		s, err := lc.Translate()
		if err != nil {
			return nil, fmt.Errorf("legacy translation error: %v", err)
		}
		e.Expr = s
	}
	return e.parse(nv, false, valid)
}

func validPaths(tokens []expr.Token, paths map[string]Path) error {
	// Validate that all left operand paths are unique. Must do this first
	// because PathSubset doesn't dedupe.
	seen := map[string]bool{}
	for _, t := range tokens {
		pm := paths[t.Value]
		realPath := pm.JSON()
		if seen[realPath] {
			return fmt.Errorf("duplicate path: %s", t.Value)
		}
		seen[realPath] = true
	}

	// Validate all unique paths don't overlap or mix data types
	return ValidatePaths(PathSubset(tokens, paths))
}
