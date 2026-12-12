// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package expr

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

func LexProjection(s string) ([]Token, error) {
	v := strings.Split(s, ",")
	tokens := make([]Token, len(v))
	for i := range v {
		p := strings.TrimSpace(v[i])
		if p == "" {
			return nil, fmt.Errorf("empty attribute")
		}
		if strings.ContainsAny(p, " \t\n") {
			return nil, fmt.Errorf("whitespace in attribute: '%s' (missing comma or attribute alias?) ", p)
		}
		tokens[i] = Token{Type: Path, Value: p}
	}
	return tokens, nil
}

func Lex(s string) ([]Token, error) {
	l := &lexer{
		input:        s,
		tokens:       []Token{},
		expectations: make([]expectFunc, 0, MaxExpectations),
	}
	for state := nextText; state != nil; {
		state = state(l)
	}
	if l.err == nil {
		if n := len(l.expectations); n != 0 {
			n -= 1
			l.expectations[n](Token{Type: EOF, Value: "at end"})
		}
		if l.paren > 0 || l.funcNo > 0 {
			l.err = fmt.Errorf("open parentheses")
		}
	}
	return l.tokens, l.err
}

type (
	stateFunc  func(*lexer) stateFunc
	expectFunc func(Token) bool
)

// MaxExpectations is the maximum number of expectations. An expectation
// is a future validation that's checked in send (when a token is completed)
// or by calling expected. Since expressions are simple and mostly fixed,
// the lexer knows for example that a Path token must follow the size Func
// token, so after send("size") it also expect(Path). On next send, the
// expectation is checked: if the current token is a Path as expected, then
// continue; else, l.err is set and parsing stops. Multiple expectations can
// be set at once (e.g. for funcs where multiple args are expected) and
// stacked to handle nested func calls. Therefore, expectations is a stack,
// popped on send/expected, and none should exist when lexing is done.
//
// The real limit is 5 because of a valid expression like this:
//
//	SET a = if_not_exists(b, if_not_exists(c, if_not_exists(d, :e)))
//
// But it's doubled just in case. Setting MaxExpectations < 5 causes errors.
// It also limits how deep operand parentheses can nest, since expectations
// are used to handle/unwrap "((a))" -> "a".
const MaxExpectations = 10

type lexer struct {
	err          error        // non-nil terminates main loop
	input        string       // expression
	verb         string       // SET, ADD, DELETE, REMOVE (if update expr)
	tokens       []Token      // return value (if no error)
	expectations []expectFunc // stack, popped in send/expected
	start        int          // input offset
	pos          int          // input current position
	width        int          // rune width
	paren        int          // parentheses count
	operand      int          // open ( where operand expected, e.g. IN((a))
	funcNo       byte         // func call depth
	cnt          byte         // IN() value count, max 100
	csv          byte         // in a CSV list (see CSV_* const below)
	closed       bool         // IN() closed by right parentheses
	between      bool         // inside "BETWEEN a AND z"
}

func (l *lexer) next() (r rune) {
	if l.pos >= len(l.input) {
		l.width = 0
		return eof
	}
	r, l.width = utf8.DecodeRuneInString(l.input[l.pos:])
	l.pos += l.width
	return r
}

func (l *lexer) expect(f ...expectFunc) {
	if len(l.expectations)+len(f) > MaxExpectations {
		l.err = fmt.Errorf("MaxExpectations reached: %d", MaxExpectations)
		return
	}
	slices.Reverse(f)
	l.expectations = append(l.expectations, f...)
}

// expectIfOnly saves f if it's the only expectation, i.e. there are no other
// expectations. This is used for notPathOrValue, which works only alone.
func (l *lexer) expectIfOnly(f expectFunc) {
	if len(l.expectations) != 0 {
		return
	}
	l.expect(f)
}

func (l *lexer) send(tt TokenType) {
	t := Token{Type: tt, Value: l.input[l.start:l.pos]}

	// Save the token only if it's what previous lexing/tokens expected
	if !l.expected(t) {
		return
	}
	l.tokens = append(l.tokens, t)

	// Unwrap paths and values like "(a)" -> "a". This is done by pushing
	// the operand back in the list of tokens and dropping the (), like:
	//   ["(", "a", ")"] -> ["a"]
	// This is done only for single token operands because in something like
	// "SET a = (b + c)" the parentheses are a group that might affect the
	// logic, so err on the side of caution and keep those parentheses.
	// But "(:val)" is not a group so just "val" has the same logical
	// consequence, if any. The distinction is important for NOT:
	// "NOT a OR b" is really "(NOT a) OR b", and "NOT (a OR b)" is explicit.
	//
	// Functions are not unwrapped, e.g. "(size(b))", "(if_not_exists(q))", etc.
	n := len(l.tokens)
	if tt == RightParentheses &&
		n > 2 && l.tokens[n-3].Is(LeftParentheses) &&
		(l.tokens[n-2].Is(Path) || l.tokens[n-2].Is(Value)) {
		l.tokens = append(l.tokens[:n-3], l.tokens[n-2]) // (x) -> x
	}

	l.start = l.pos
}

func (l *lexer) expected(t Token) bool {
	n := len(l.expectations)
	if n == 0 {
		return true
	}
	n -= 1
	ok := l.expectations[n]
	l.expectations = l.expectations[:n]
	return ok(t)
}

func (l *lexer) peek() rune {
	r := l.next()
	l.backup()
	return r
}

func (l *lexer) backup() {
	l.pos -= l.width
}

func (l *lexer) ignore() {
	l.start = l.pos
}

func isAlphaNumeric(r rune) bool {
	return (r >= 'a' && r <= 'z') ||
		(r >= 'A' && r <= 'Z') ||
		(r >= '0' && r <= '9')
}

const (
	CSV_NONE byte = iota
	CSV_EXPRESSIONS
	CSV_PATHS
	CSV_PATH_VALUE_PAIRS
	CSV_OPERANDS
)

func nextText(l *lexer) stateFunc {
	if l.err != nil {
		return nil
	}

	var r rune

	// Skip leading spaces
	for r = l.next(); r != eof && r == ' '; r = l.next() {
		l.ignore()
	}
	if r == eof {
		return nil
	}

	// Start of next text
	switch {
	case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r == '_' || r == '#' || r == ':':
		l.backup()
		return inIdent(l)
	case r == '<' || r == '>':
		l.backup()
		return inCmp(l)
	case r == '+' || r == '-':
		if l.verb != "SET" {
			l.err = fmt.Errorf("at offset %d: +/- valid only in SET expression", l.pos-1)
			return nil
		}
		l.send(PlusMinus)
		l.expect(l.yieldsValue, l.isCommaOrVerb)
	case r == '=':
		l.send(Equal)
		l.expect(l.yieldsValue)
	case r == ',':
		if l.funcNo > 0 {
			if !l.expected(Token{Type: Comma}) {
				return nil
			}
			// Commas between func args are suppressed (not sent) because
			// there are no variadic funcs. Other code presumes this lexer
			// has verified that each func has the proper number (and type)
			// of args. So when a SQL store sees contains() it knows exactly
			// 2 args follow. Furthermore, DDB funcs across all expressions
			// don't nest more then 3 deep, like:
			//   if_not_exists(a, list_append(b, :v))
			// However, an actual AST might be required later to make nested
			// functions easier for other code.
			l.ignore()
		} else {
			l.send(Comma)
			switch l.csv {
			case CSV_EXPRESSIONS:
				l.expect(l.isNewExpr)
			case CSV_PATHS:
				l.expect(l.isPath)
			case CSV_PATH_VALUE_PAIRS:
				l.expect(l.isPath, l.isValue)
			case CSV_OPERANDS:
			// inOperand already pushed another inOperand expectation
			default:
				l.err = fmt.Errorf("at offset %d: got unexpected comma", l.pos-1)
				return nil
			}
		}
	case r == '(':
		if l.funcNo > 0 {
			l.err = fmt.Errorf("unexpected ( in IN or func list")
			return nil
		} else {
			l.paren += 1
			l.send(LeftParentheses)
			if l.operand > 0 {
				l.expect(l.yieldsValue, l.isClosed)
			} else {
				l.expect(l.isNewExpr)
			}
		}
	case r == ')':
		if l.funcNo > 0 || (l.csv == CSV_OPERANDS && l.operand == 0) {
			if l.funcNo > 0 {
				l.funcNo -= 1
			}
			if !l.expected(Token{Type: RightParentheses}) {
				return nil
			}
			l.ignore()
		} else {
			l.paren -= 1
			if l.paren < 0 {
				l.err = fmt.Errorf("unbalanced parentheses")
				return nil
			}
			l.send(RightParentheses)
		}
		l.expectIfOnly(l.notUnexpectedOperand)
	case r >= '0' && r <= '9':
		l.err = fmt.Errorf("ident cannot start with number: %s", string(r))
		return nil
	default:
		l.err = fmt.Errorf("invalid character: %s", string(r))
		return nil
	}

	return nextText(l)
}

func inIdent(l *lexer) stateFunc {
	r := l.next() // first char

	// Attribute names can contain any characters, but these have higher
	// precedent
	for r != ' ' &&
		r != ',' &&
		r != '=' &&
		r != '<' &&
		r != '>' &&
		r != '+' &&
		r != '-' &&
		r != '(' &&
		r != ')' &&
		r != eof {
		r = l.next()
	}
	l.backup()
	ident := l.input[l.start:l.pos]

	// Attribute alias (#a) or value (:v)?
	firstChar := rune(l.input[l.start])
	if firstChar == '#' || firstChar == ':' {
		if len(ident) < 2 {
			l.err = fmt.Errorf("alias less than 2 characters: %s", ident)
			return nil
		}
		secondChar := rune(l.input[l.start+1])
		if !isAlphaNumeric(secondChar) && secondChar != '_' {
			l.err = fmt.Errorf("invalid alias: %s", ident)
			return nil
		}
		if l.csv == CSV_OPERANDS {
			l.cnt += 1
		}
		if firstChar == '#' {
			l.send(Path)
			l.expectIfOnly(l.notUnexpectedOperand)
		} else { // :val
			l.send(Value)
			l.expectIfOnly(l.notUnexpectedOperand)
		}
		return nextText(l)
	}

	// Function? These are case sensitive, so don't lowercase.
	if _, ok := Functions[ident]; ok { //
		if l.csv == CSV_OPERANDS {
			l.cnt += 1
		}
		l.send(Func)
		return inList(l, ident)
	}

	// Keyword? These are case-insensitive, so uppercase for consistency.
	switch v := strings.ToUpper(ident); v {
	case "SET", "ADD", "DELETE", "REMOVE": // update expr
		l.send(Verb)
		l.verb = v
		switch v {
		case "ADD", "DELETE":
			l.expect(l.isPath, l.isValue, l.isCommaOrVerb)
			l.csv = CSV_PATH_VALUE_PAIRS
		case "SET":
			l.expect(l.isPath)
			l.csv = CSV_PATHS
		case "REMOVE":
			l.expect(l.isPath, l.isCommaOrVerb)
			l.csv = CSV_EXPRESSIONS
		}
		return nextText(l)
	case "BETWEEN":
		return inBetween(l)
	case "IN":
		l.send(In)
		return inList(l, "")
	case "AND":
		if l.between {
			l.send(And)
		} else {
			if l.verb != "" {
				l.err = fmt.Errorf("at offset %d: logical AND not allowed in %s", l.pos-1, l.verb)
				return nil
			}
			l.send(LogicalAnd)
			l.expect(l.isNewExpr)
		}
		return nextText(l)
	case "OR":
		if l.verb != "" {
			l.err = fmt.Errorf("at offset %d: logical OR not allowed in %s", l.pos-1, l.verb)
			return nil
		}
		l.send(LogicalOr)
		l.expect(l.isNewExpr)
		return nextText(l)
	case "NOT":
		if l.verb != "" {
			l.err = fmt.Errorf("at offset %d: logical NOT not allowed in %s", l.pos-1, l.verb)
			return nil
		}
		l.send(LogicalNot)
		l.expect(l.isNewExpr)
		return nextText(l)
	}

	// Must be a attribute name like "Title" that doesn't need an alias.
	if n := strings.Count(ident, "."); n+1 > 32 {
		l.err = fmt.Errorf("path too deep: %s; %d attributes, max 32", ident, n+1)
		return nil
	}
	if l.csv == CSV_OPERANDS {
		l.cnt += 1
	}
	l.send(Path)
	l.expectIfOnly(l.notUnexpectedOperand)
	return nextText(l)
}

func inBetween(l *lexer) stateFunc {
	l.between = true
	l.send(Between)
	f := func(t Token) bool {
		l.between = false
		return l.yieldsValue(t)
	}
	l.expect(l.yieldsValue, l.isAnd, f)
	return nextText(l)
}

func inList(l *lexer, fn string) stateFunc {
	r := l.next() // first char
	if r != '(' {
		for r == ' ' && r != eof {
			r = l.next()
		}
		if r != '(' {
			l.err = fmt.Errorf("IN or func not followed by left (opening) parentheses")
			return nil
		}
	}
	if fn != "" { // start function
		l.funcNo += 1
		e := make([]expectFunc, 0, 4)
		args := Functions[fn]
		for i, a := range args {
			switch a {
			case FuncArgPath:
				e = append(e, l.isPath)
			case FuncArgValue:
				e = append(e, l.isValue)
			case FuncArgYieldsValue:
				e = append(e, l.yieldsValue)
			}
			if i < len(args)-1 {
				e = append(e, l.isComma)
			}
		}
		e = append(e, l.isDepth(l.funcNo-1))
		l.expect(e...)
	} else { // start list
		// IN() must contain at least 1 operand. The closing ) calls
		// l.expected(Token{Type: RightParentheses}) that triggers this
		// expectation.
		l.expect(l.inOperand)
		l.csv = CSV_OPERANDS
		l.cnt = 0
		l.closed = false
	}
	l.start = l.pos
	return nextText(l)
}

func inCmp(l *lexer) stateFunc {
	// <> < <= > >=
	r := l.next()
	p := l.peek()
	if r == '<' && p == '>' {
		l.next()
		l.send(NotEqual)
	} else if p == '=' { // <= or >=
		l.next()
		l.send(Cmp)
	} else {
		l.send(Cmp)
	}
	l.expect(l.yieldsValue)
	return nextText(l)
}

// -- Expectations ----------------------------------------------------------

func (l *lexer) yieldsValue(t Token) bool {
	if t.Is(Value) || t.Is(Path) || t.Is(Func) {
		return true
	}

	// Superfluous () around operands are allowed, so "(a) = (b)" instead of
	// just "a = b". Technically "(a)" yields a value, but the parentheses are
	// logically vacuous, so for paths and values they're removed in send.
	// Moreover, mlrd allows "(((a)))" whereas DDB returns HTTP 400.
	if t.Is(LeftParentheses) {
		l.operand += 1
		return true
	}

	l.err = fmt.Errorf("at offset %d: got %s, expected operand (path, value, or size())", l.pos-1, t)
	return false
}

func (l *lexer) isAnd(t Token) bool {
	if t.Is(And) {
		return true
	}
	l.err = fmt.Errorf("at offset %d: got %s, expected AND (for BETWEEN)", l.pos-1, t)
	return false
}

func (l *lexer) isComma(t Token) bool {
	if t.Is(Comma) {
		return true
	}
	l.err = fmt.Errorf("at offset %d: got %v, expected comma", l.pos-1, t)
	return false
}

func (l *lexer) isNewExpr(t Token) bool {
	switch t.Type {
	case Path, Value, Func, LogicalNot, LeftParentheses:
		return true
	}
	l.err = fmt.Errorf("at offset %d: got %s, expected new expression", l.pos-1, t)
	return false
}

func (l *lexer) isPath(t Token) bool {
	if t.Type == Path {
		return true
	}
	l.err = fmt.Errorf("at offset %d: got %s, expected path", l.pos-1, t)
	return false
}

func (l *lexer) isValue(t Token) bool {
	if t.Type == Value {
		return true
	}
	l.err = fmt.Errorf("at offset %d: got %s, expected value", l.pos-1, t)
	return false
}

func (l *lexer) isDepth(i byte) expectFunc {
	return func(t Token) bool {
		if l.funcNo == i {
			return true
		}
		l.err = fmt.Errorf("at offset %d: parent function not closed: %v (depth %d != %d)", l.pos-1, t, l.funcNo, i)
		return false
	}
}

func (l *lexer) inOperand(t Token) bool {
	// Right ) closes IN(), but there's must be at least 1 value
	if t.Is(RightParentheses) {
		l.closed = true
		l.csv = CSV_NONE
		if l.cnt == 0 {
			l.err = fmt.Errorf("empty IN()")
			return false
		}
		prevToken := l.tokens[len(l.tokens)-1]
		if prevToken.Is(Comma) {
			l.err = fmt.Errorf("IN() has trailing comma (missing value?)")
			return false
		}
		return true
	}

	// EOF is ok only if IN() is closed. This happens because there's always
	// +1 expectation for another inOperand, since the list can have N-many
	// values. When Parse stops, len(l.expect) > 0 and this func runs again,
	// given the special EOF pseudo-token. This means the expr ends with IN().
	if t.Is(EOF) {
		if !l.closed {
			l.err = fmt.Errorf("IN() not closed")
			return false
		}
		return true
	}

	// Commas after values are expected; each means to expect another value
	if l.cnt >= 1 && t.Is(Comma) {
		prevToken := l.tokens[len(l.tokens)-1]
		if prevToken.Is(Comma) {
			l.err = fmt.Errorf("two commas in IN() (missing value?)")
			return false
		}
		l.expect(l.inOperand)
		return true
	}

	// IN value must be an operand, i.e. something that yields a value
	val := t.Is(Value) || t.Is(Path) || t.Is(Func) || t.Is(LeftParentheses)
	if !val {
		l.err = fmt.Errorf("at offset %d: got %s, expected operand in IN()", l.pos-1, t)
		return false
	}

	n := l.cnt // already counts t unless it's (
	if t.Is(LeftParentheses) {
		l.operand += 1
		n += 1
	}

	// 2nd+ values must follow a comma, so "IN(:a :b)" isn't valid
	if n > 1 {
		prevToken := l.tokens[len(l.tokens)-1]
		if !prevToken.Is(Comma) {
			l.err = fmt.Errorf("expected comma after %v, before %v", prevToken, t)
			return false
		}

		if n > 100 {
			l.err = fmt.Errorf("too many IN() values: max 100")
			return false
		}
	}

	// All valid, more ", values" might follow
	l.expect(l.inOperand)
	return true
}

// isClosed expects the ) that closes a wrapped operand: "(a)", a binary
// expression like "SET c = (c + :n)", or functions "(size(b))". The first,
// which are paths and values, are unwrapped in send because "(a)" = "a".
func (l *lexer) isClosed(t Token) bool {
	if t.Is(RightParentheses) {
		l.operand -= 1
		return true
	}
	if t.Is(PlusMinus) {
		l.expect(l.isClosed)
		return true
	}
	l.err = fmt.Errorf("at offset %d: got %s, expected ) to close operand", l.pos-1, t)
	return false
}

func (l *lexer) isCommaOrVerb(t Token) bool {
	if t.Is(LeftParentheses) || t.Is(RightParentheses) {
		l.expect(l.isCommaOrVerb)
		return true
	}
	if t.Is(Comma) || t.Is(Verb) || t.Is(EOF) {
		return true
	}
	l.err = fmt.Errorf("at offset %d: got %s, expected comma or verb", l.pos-1, t)
	return false
}

// notUnexpectedOperand catches syntax errors like "a x = :v" or "a = :v x"
// "size(a) size(a)", and "a=x NOT b=y". Path "x", the second "size" func,
// and the "NOT" are invalid as written.
//
// Except for closing ), it must be saved with expectIfOnly so it doesn't
// interfere with other expectations where two adjacent path/values are
// value, like "ADD p :v", and as such have already set various expectations.
func (l *lexer) notUnexpectedOperand(t Token) bool {
	if !(t.Is(Path) || t.Is(Value) || t.Is(Func) || t.Is(LogicalNot) || t.Is(LeftParentheses)) {
		return true
	}
	l.err = fmt.Errorf("at offset %d: unexpected operand or NOT: %s", l.start, t)
	return false
}
