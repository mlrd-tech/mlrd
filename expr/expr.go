// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

// Package expr provides a validating lexer that tokenise expressions.
// It does not provide an AST because, so far, expressions are simple enough to
// map directly to SQL JSON functions. But an AST might be added later because
// mapping nested functions is non-trivial (e.g. mysql/update_expr.go).
package expr

type TokenType int

const (
	Unknown          TokenType = iota
	Verb                       // SET, ADD, DELETE, REMOVE
	Path                       // attributes, aliases, and paths: a, #a, a.b, etc.
	Value                      // :v
	Func                       // attribute_exists(...)
	Equal                      // =
	NotEqual                   // <>
	Cmp                        // < <= > >=
	PlusMinus                  // + or -
	Between                    // BETWEEN in "BETWEEN x AND y"
	And                        // AND in "BETWEEN x AND y"
	In                         // IN (...)
	LogicalAnd                 // AND
	LogicalOr                  // OR
	LogicalNot                 // NOT
	LeftParentheses            // (
	RightParentheses           // )
	Comma                      // ,

	EOF // pseudo token, must be last
)

type Token struct { // betteralign:ignore
	Type  TokenType
	Value string
}

func (t Token) Is(tt TokenType) bool { return t.Type == tt }
func (t Token) EOF() bool            { return t.Type == EOF }
func (t Token) Empty() bool          { return t.Type == Unknown }

const eof rune = -1

func (t TokenType) String() string {
	switch t {
	case Unknown:
		return "Unknown"
	case Verb:
		return "Verb"
	case Path:
		return "Path"
	case Value:
		return "Value"
	case Func:
		return "Func"
	case Equal:
		return "Equal"
	case NotEqual:
		return "NotEqual"
	case Cmp:
		return "Cmp"
	case PlusMinus:
		return "PlusMinus"
	case Between:
		return "Between"
	case And:
		return "And"
	case In:
		return "In"
	case LogicalAnd:
		return "LogicalAnd"
	case LogicalOr:
		return "LogicalOr"
	case LogicalNot:
		return "LogicalNot"
	case LeftParentheses:
		return "LeftParentheses"
	case RightParentheses:
		return "RightParentheses"
	case Comma:
		return "Comma"
	case EOF:
		return "EOF"
	}
	panic("invalid TokenType")
}

const (
	FuncArgNone        byte = iota
	FuncArgPath             // attrib, a.b, foo[1].bar, etc.
	FuncArgValue            // :v
	FuncArgYieldsValue      // #a, :v, or func that is/evaluates/returns value
)

var Functions = map[string][]byte{
	"attribute_exists":     {FuncArgPath},                            // bool
	"attribute_not_exists": {FuncArgPath},                            // bool
	"attribute_type":       {FuncArgPath, FuncArgValue},              // bool
	"begins_with":          {FuncArgPath, FuncArgValue},              // bool
	"contains":             {FuncArgPath, FuncArgValue},              // bool
	"size":                 {FuncArgPath},                            // number
	"if_not_exists":        {FuncArgPath, FuncArgYieldsValue},        // Value; only update SET
	"list_append":          {FuncArgYieldsValue, FuncArgYieldsValue}, // List;  only update SET
}

const (
	COND   = "condition"
	FILTER = "filter"
	KEY    = "key condition"
	PROJ   = "projection"
	UPDATE = "update"
)
