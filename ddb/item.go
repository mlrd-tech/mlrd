// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package ddb

import (
	"bytes"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	merr "github.com/mlrd-tech/mlrd/errors"
	"github.com/shopspring/decimal"
)

type Code byte

const (
	ZERO Code = iota
	S
	N
	B
	BOOL
	NULL
	M
	L
	SS
	NS
	BS
	// --
	QM
	QL
)

func NewCode(s string) Code {
	switch s {
	case "S":
		return S
	case "N":
		return N
	case "B":
		return B
	case "BOOL":
		return BOOL
	case "NULL":
		return NULL
	case "M":
		return M
	case "L":
		return L
	case "SS":
		return SS
	case "NS":
		return NS
	case "BS":
		return BS
	}
	return ZERO
}

func (c Code) String() string {
	switch c {
	case S:
		return "S"
	case N:
		return "N"
	case B:
		return "B"
	case BOOL:
		return "BOOL"
	case NULL:
		return "NULL"
	case M:
		return "M"
	case L:
		return "L"
	case SS:
		return "SS"
	case NS:
		return "NS"
	case BS:
		return "BS"
	case QM:
		return "QM"
	case QL:
		return "QL"
	}
	return "" // ZERO
}

// IsScalar returns true for S, N, B, BOOL, and NULL.
func (c Code) IsScalar() bool {
	return c == S || c == N || c == B || c == BOOL || c == NULL
}

func (c Code) IsZero() bool {
	return c == ZERO
}

// Set encodes SS, NS, and BS as map keys, all value = 0. This is because
// neither JSON nor SQL have built-in methods for sets with unique values.
// For example, JSON_MERGE_PATCH in MySQL works on JSON docs, not lists.
type Set = map[string]byte

func NewSet(vals ...string) Set {
	s := Set{}
	for i := range vals {
		s[vals[i]] = 0
	}
	return s
}

type Number = decimal.Decimal

func NewNumber(s string) (Number, error) {
	return decimal.NewFromString(s)
}

var Zero Value

type Value struct { // betteralign:ignore
	Code Code
	Data any
}

func (v Value) IsZero() bool {
	return v.Code == 0 && v.Data == nil
}

// Same returns true if w has the same S, N, or B value. This is not Equal
// and can't be called Equal, else go-test/deep.Equal will use it. This is
// currently only used by Table.Same.
func (v Value) Same(w Value) bool {
	if v.Code != w.Code {
		return false
	}
	switch v.Code {
	case S:
		return v.Data.(string) == w.Data.(string)
	case N:
		vN := asNumber(v.Data)
		wN := asNumber(w.Data)
		return vN.Equal(wN)
	case B:
		return bytes.Equal(v.Data.([]byte), w.Data.([]byte))
	}
	return false
}

func (v Value) Gt(w Value) bool {
	if v.Code != w.Code {
		return false
	}
	switch v.Code {
	case S:
		return v.Data.(string) > w.Data.(string)
	case N:
		vN := asNumber(v.Data)
		wN := asNumber(w.Data)
		return vN.GreaterThan(wN)
	case B:
		return bytes.Compare(v.Data.([]byte), w.Data.([]byte)) == 1
	}
	return false
}

func asNumber(v any) Number {
	n, ok := v.(Number)
	if ok {
		return n
	}
	// If v isn't string, let it panic becuase there's a serious bug if
	// an N value is not Number or string
	n, _ = NewNumber(v.(string))
	return n
}

var (
	MarshalZeroValues = false // true only for testing
	MarshalQCodes     = false // true only for testing
)

func (a Value) MarshalJSON() ([]byte, error) {
	// Directly encoding S, N, and B strings like
	//   s := `{"` + a.Code.String() + `":"` + a.Data.(string) + `"}`
	// is an order of magnitude faster: ~40ns vs. ~550ns. However it's
	// wrong: certain non-printed chars like \n, \r, and \t must be
	// escaped. Easy enough, but "control characters (U+0000 through U+001F)
	// must be escaped with \u followed by four hexadecimal digits representing
	// its Unicode code point (e.g., \u000A for newline)." And also
	// double quote (") and forward slash (/). So the risk of getting
	// this wrong is too high. But still:
	if a.Code == ZERO && !MarshalZeroValues {
		return nil, fmt.Errorf("ZERO value not pruned")
	}
	if (a.Code == QM || a.Code == QL) && !MarshalQCodes {
		return nil, fmt.Errorf("Q-code not coverted: %+v", a)
	}
	v := map[string]any{
		a.Code.String(): a.Data,
	}
	return json.Marshal(v)
}

func (a *Value) UnmarshalJSON(b []byte) error {
	var v map[string]any
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	return a.build(v)
}

func (a *Value) build(v map[string]any) error {
	if len(v) > 1 {
		return fmt.Errorf("more than 1 value: %v", v)
	}
	for k := range v {
		a.Code = NewCode(k)
		var err error
		switch a.Code {
		case S:
			if a.Data, _, err = isString(v[k]); err != nil {
				return err
			}
		case N:
			if a.Data, _, err = isNumber(v[k]); err != nil {
				return err
			}
		case B:
			if _, a.Data, err = isBinary(v[k]); err != nil {
				return err
			}
		case BOOL, NULL:
			tf, ok := v[k].(bool)
			if !ok {
				return fmt.Errorf("BOOL/NULL value '%v' is type %T not bool", v[k], v[k])
			}
			if a.Code == NULL && tf != true {
				return fmt.Errorf("%s: {BOOL, false} not allowed, must be true", k)
			}
			a.Data = tf
		case M, QM:
			if _, ok := v[k].(map[string]any); !ok {
				return fmt.Errorf("M value '%v' is type %T not map[string]any", v[k], v[k])
			}
			subitem := Item{}
			for k2, v2 := range v[k].(map[string]any) {
				m, ok := v2.(map[string]any)
				if !ok {
					return fmt.Errorf("M value '%v' is type %T not map[string]any", v2, v2)
				}
				var subval Value
				if err := subval.build(m); err != nil {
					return err
				}
				subitem[k2] = subval
			}
			a.Data = subitem
		case L, QL:
			ls, ok := v[k].([]any)
			if !ok {
				return fmt.Errorf("L value '%v' is type %T not []any", v[k], v[k])
			}
			sublist := make([]Value, len(ls))
			for i, v2 := range ls {
				m, ok := v2.(map[string]any)
				if !ok {
					return fmt.Errorf("L value '%v' is type %T not map[string]any", v2, v2)
				}
				var subval Value
				if err := subval.build(m); err != nil {
					return err
				}
				sublist[i] = subval
			}
			a.Data = sublist
		case SS, NS, BS:
			var set Set
			switch s := v[k].(type) {
			case []any: // DDB
				var check func(any) (string, []byte, error)
				switch a.Code {
				case SS:
					check = isString
				case NS:
					check = isNumber
				case BS:
					check = isBinary
				}
				set = Set{}
				for i, v2 := range s {
					s, _, err := check(v2)
					if err != nil {
						return fmt.Errorf("%s %d: %s", a.Code, i, err)
					}
					if _, ok := set[s]; ok {
						return merr.BadRequest(merr.B_INVALID, "", "duplicate value in "+k)
					}
					set[s] = 0
				}
				a.Data = set
			case map[string]any: // SQL
				set = Set{}
				for sk := range s {
					set[sk] = 0
				}
				a.Data = set
			case Set: // intenral and tests
				set = s
			default:
				return fmt.Errorf("SS/NS/BS value is unknown type: %T", v[k])
			}
			if len(set) == 0 {
				return fmt.Errorf("empty %s not allowed", a.Code)
			}
		default:
			return fmt.Errorf("invalid data type: %s", k)
		}
	}
	return nil
}

func isString(v any) (string, []byte, error) {
	s, ok := v.(string)
	if !ok {
		return "", nil, fmt.Errorf("S value '%v' is type %T not string", v, v)
	}
	return s, nil, nil
}

func isNumber(v any) (string, []byte, error) {
	s, ok := v.(string)
	if !ok {
		return "", nil, fmt.Errorf("N value '%v' is type %T not string", v, v)
	}
	var err error
	d, err := decimal.NewFromString(s)
	if err != nil {
		return "", nil, fmt.Errorf("N value '%v' is invalid number: %s", v, err)
	}
	return d.String(), nil, nil
}

func isBinary(v any) (string, []byte, error) {
	switch v := v.(type) {
	case string:
		b, err := base64.StdEncoding.DecodeString(v)
		if err != nil {
			return "", nil, fmt.Errorf("B value '%v' is invalid base64-encoded string: %s", v, err)
		}
		return v, b, nil
	case []byte:
		return base64.StdEncoding.EncodeToString(v), v, nil
	}
	return "", nil, fmt.Errorf("B value '%v' is type %T not byte array or base64-encoded string", v, v)
}

func (a Value) AV() types.AttributeValue {
	return encodeAV(a)
}

func (a Value) Set() string {
	s := a.Data.(Set)
	bytes, _ := json.Marshal(s)
	return string(bytes)
}

// Empty returns true for S and N that are empty strings and B with zero bytes.
// It's used by Index.HasValues to check for empty key values.
func (a Value) Empty() bool {
	switch a.Code {
	case S, N:
		if s, ok := a.Data.(string); !ok || strings.TrimSpace(s) == "" {
			return true
		}
	case B:
		if s, ok := a.Data.([]byte); !ok || len(s) == 0 {
			return true
		}
	}
	return false // right type, not empty
}

type ValueScanner struct {
	p    *Item
	A    string
	list []Value
	I    int
	Len  int
	Code Code
}

var _ sql.Scanner = &ValueScanner{}

func (s *ValueScanner) Scan(src any) error {
	if src == nil {
		return nil
	}
	var v Value
	b, ok := src.([]byte)
	if !ok {
		return fmt.Errorf("%+v: Scan received %T, expected []byte", s, src)
	}
	if s.Code == ZERO {
		if err := json.Unmarshal(b, &v); err != nil {
			return err
		}
	} else { // key column data: "foo"
		v.Code = s.Code // S or B
		switch s.Code {
		case S:
			v.Data = string(b)
		case N:
			d, err := decimal.NewFromString(string(b))
			if err != nil {
				return fmt.Errorf("%v: invalid number: %s", src, err)
			}
			v.Data = d
		case B:
			v.Data = bytes.Clone(b)
		}
	}
	s.Len = len(b)

	if s.list != nil {
		s.list[s.I] = v
	} else {
		(*s.p)[s.A] = v
	}
	return nil
}

type Item map[string]Value

func NewItem(av map[string]types.AttributeValue) Item {
	if av == nil {
		return nil
	}
	item := Item{}
	for attrib, val := range av {
		item[attrib] = decodeAV(val)
	}
	return item
}

func decodeAV(val types.AttributeValue) Value {
	switch val.(type) {
	// Scalar
	case *types.AttributeValueMemberS:
		return Value{Code: S, Data: val.(*types.AttributeValueMemberS).Value}
	case *types.AttributeValueMemberN:
		return Value{Code: N, Data: val.(*types.AttributeValueMemberN).Value}
	case *types.AttributeValueMemberB:
		return Value{Code: B, Data: val.(*types.AttributeValueMemberB).Value}
	case *types.AttributeValueMemberBOOL:
		return Value{Code: BOOL, Data: val.(*types.AttributeValueMemberBOOL).Value}
	case *types.AttributeValueMemberNULL:
		return Value{Code: NULL, Data: val.(*types.AttributeValueMemberNULL).Value}

	// Map and List
	case *types.AttributeValueMemberM:
		submap := Item{}
		for k, v := range val.(*types.AttributeValueMemberM).Value {
			submap[k] = decodeAV(v)
		}
		return Value{M, submap}
	case *types.AttributeValueMemberL:
		set := make([]Value, len(val.(*types.AttributeValueMemberL).Value))
		for i, v := range val.(*types.AttributeValueMemberL).Value {
			set[i] = decodeAV(v)
		}
		return Value{L, set}

	// Sets
	case *types.AttributeValueMemberSS:
		ss := val.(*types.AttributeValueMemberSS).Value
		v := Set{}
		for _, s := range ss {
			v[s] = 0
		}
		return Value{SS, v}
	case *types.AttributeValueMemberNS:
		// For consitency with how Item gets decoded from JSON
		ns := val.(*types.AttributeValueMemberNS).Value
		v := Set{}
		for _, s := range ns {
			v[s] = 0
		}
		return Value{NS, v}
	case *types.AttributeValueMemberBS:
		// For consitency with how Item gets decoded from JSON
		bs := val.(*types.AttributeValueMemberBS).Value
		v := Set{}
		for i := range bs {
			s := base64.StdEncoding.EncodeToString(bs[i])
			v[s] = 0
		}
		return Value{BS, v}
	}
	panic(fmt.Sprintf("decodeAV: unknown AttributeValue type: %#v", val))
}

func (item Item) AV() map[string]types.AttributeValue {
	if len(item) == 0 {
		// Cannot be an empty map, DDB will return http 400:
		//   ValidationException: ExpressionAttributeValues must not be empty
		return nil
	}
	av := map[string]types.AttributeValue{}
	for attrib, val := range item {
		av[attrib] = encodeAV(val)
	}
	return av
}

func encodeAV(val Value) types.AttributeValue {
	switch val.Code {
	// Scalar
	case S:
		return &types.AttributeValueMemberS{Value: val.Data.(string)}
	case N:
		return &types.AttributeValueMemberN{Value: val.Data.(string)}
	case B:
		switch v := val.Data.(type) {
		case string:
			bytes, err := base64.StdEncoding.DecodeString(v)
			if err != nil {
				panic("encodeAV: base64.StdEncoding.DecodeString: " + err.Error())
			}
			return &types.AttributeValueMemberB{Value: bytes}
		case []byte:
			return &types.AttributeValueMemberB{Value: v}
		}
	case BOOL:
		return &types.AttributeValueMemberBOOL{Value: val.Data.(bool)}
	case NULL:
		return &types.AttributeValueMemberNULL{Value: val.Data.(bool)}

	// Map and List
	case M:
		submap := map[string]types.AttributeValue{}
		for attrib, vals := range val.Data.(Item) {
			submap[attrib] = encodeAV(vals)
		}
		return &types.AttributeValueMemberM{Value: submap}
	case L:
		ls := val.Data.([]Value)
		set := make([]types.AttributeValue, len(ls))
		for i, li := range ls {
			set[i] = encodeAV(li)
		}
		return &types.AttributeValueMemberL{Value: set}

	// Sets
	case SS, NS, BS:
		set := val.Data.(Set)
		vals := make([]string, len(set))
		i := 0
		for k := range set {
			vals[i] = k
			i++
		}
		if testing.Testing() { // vals from map keys so rand order;
			slices.Sort(vals) // make tests stable
		}
		switch val.Code {
		case SS:
			return &types.AttributeValueMemberSS{Value: vals}
		case NS:
			return &types.AttributeValueMemberNS{Value: vals}
		case BS:
			b := make([][]byte, len(vals))
			for i, s := range vals {
				var err error
				b[i], err = base64.StdEncoding.DecodeString(s)
				if err != nil {
					panic("encodeAV: base64.StdEncoding.DecodeString: " + err.Error())
				}
			}
			return &types.AttributeValueMemberBS{Value: b}
		}
	}
	panic("encodeAV: invalid code")
}

func (item Item) ConvertSets() {
	for attrib, val := range item {
		switch val.Code {
		case M, QM:
			subitem := val.Data.(Item)
			subitem.ConvertSets()
		case L, QL:
			sublist := val.Data.([]Value)
			for i, lv := range sublist {
				switch lv.Code {
				case M, QM:
					subitem := lv.Data.(Item)
					subitem.ConvertSets()
				case L:
					item.valuesInList(attrib, lv)
				case SS, NS, BS:
					sublist[i] = convertSet(lv)
				}
			}
		case SS, NS, BS:
			item[attrib] = convertSet(val)
		}
	}
}

func (item Item) valuesInList(attrib string, val Value) {
	list := val.Data.([]Value)
	for i, lv := range list {
		switch lv.Code {
		case M, QM:
			subitem := lv.Data.(Item)
			subitem.ConvertSets()
		case L, QL:
			item.valuesInList(attrib, lv)
		case SS, NS, BS:
			list[i] = convertSet(lv)
		}
	}
}

// Convert ddb.Set back to []string for JSON marshalling to DDB client.
func convertSet(val Value) Value {
	set := val.Data.(Set)
	vals := make([]string, len(set))
	i := 0
	for k := range set {
		vals[i] = k
		i++
	}
	return Value{val.Code, vals}
}

// Prune remove QM and QL values. These are special values used only by
// Prepare and Projection to differentiate an empty map/list because no
// value was read (i.e. path doesn't exist) versus a literal empty map/list
// (e.g. {M: {}} and {L: []})that DDB allows. QM/QL with values are converted
// to M/L because Q-codes error on JSON encode to detect leaks of these
// internal-only codes.
func (item Item) Prune() {
	for attrib, val := range item {
		switch val.Code {
		case ZERO:
			delete(item, attrib)
		case QM:
			subitem := val.Data.(Item)
			subitem.Prune()
			if len(subitem) == 0 {
				delete(item, attrib)
			} else {
				item[attrib] = Value{Code: M, Data: subitem}
			}
		case QL:
			newList := item.pruneList(attrib, val)
			if newList.Data == nil {
				delete(item, attrib)
			} else {
				item[attrib] = newList
			}
		}
	}
}

func (item *Item) pruneList(attrib string, list Value) Value {
	var vals []Value
	switch list.Data.(type) {
	case []Value:
		vals = list.Data.([]Value) // top-level L not created in Project
	case *[]Value:
		vals = *list.Data.(*[]Value) // sub-level L created in Project
	}

	cutset := map[int]bool{}
	for i, listval := range vals {
		switch listval.Code {
		case ZERO:
			cutset[i] = true
		case QM:
			subitem := listval.Data.(Item)
			subitem.Prune()
			if len(subitem) == 0 {
				cutset[i] = true
			} else {
				vals[i] = Value{Code: M, Data: subitem} // QM -> M
			}
		case QL:
			sublist := item.pruneList(attrib, listval)
			if sublist.Data == nil { // || len(sublist.Data.([]Value)) == 0 {
				cutset[i] = true
			} else {
				vals[i] = sublist // QL -> L
			}
		}
	}

	if len(cutset) == 0 {
		list.Code = L // QL -> L
		return list
	}

	if len(cutset) == len(vals) {
		return Value{}
	}

	// Delete some values
	keeplist := make([]Value, 0, len(vals)-len(cutset))
	for x := range vals {
		if cutset[x] {
			continue
		}
		keeplist = append(keeplist, vals[x])
	}
	return Value{Code: L, Data: keeplist} // QL -> L
}

func (item Item) Validate(keyCodes map[string]Code) error {
	for k, code := range keyCodes {
		v, ok := item[k]
		if !ok {
			continue
		}
		if v.Code != code {
			return fmt.Errorf("key attribute %s: invalid value type: %s, should be %s", k, v.Code, code)
		}
	}
	return nil
}

func (item Item) Scan(src any) error {
	if src == nil {
		return nil
	}
	var j json.RawMessage
	var ok bool
	j, ok = src.([]byte)
	if !ok {
		return fmt.Errorf("Item.Scan: src not []byte")
	}
	return json.Unmarshal(j, &item)
}
