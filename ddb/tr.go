// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package ddb

import (
	"fmt"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/mlrd-tech/mlrd/expr"
)

type LegacyUpdateAction struct {
	Value  Value
	Action string
}

// LegacyUpdate translates Actions to UpdateExpression, Names, and Values.
// It implements the NameValue interface because when legacy params are used,
// names and values come from the translation, not ExpressionAttributeNames
// and ExpressionAttributeValues.
type LegacyUpdate struct {
	// Input
	Actions map[string]LegacyUpdateAction `deep:"-"`

	// Outputs
	UpdateExpression string
	Names            map[string]string
	Values           Item
}

func (lu *LegacyUpdate) Translate() error {
	if lu.Names == nil {
		lu.Names = map[string]string{}
	}
	if lu.Values == nil {
		lu.Values = Item{}
	}
	put := make([]string, 0, len(lu.Actions))
	del := make([]string, 0, len(lu.Actions))
	add := make([]string, 0, len(lu.Actions))
	rem := make([]string, 0, len(lu.Actions))
	var aNo, valNo, valLen int
	attribs := slices.Collect(maps.Keys(lu.Actions))
	sort.Strings(attribs) // for test stability
	for _, attrib := range attribs {
		action := lu.Actions[attrib]

		if MustAlias(attrib) {
			aNo += 1
			alias := "#lu" + strconv.Itoa(aNo)
			lu.Names[alias] = attrib
			attrib = alias // use alias in expression
		}

		valNo += 1
		val := ":lu" + strconv.Itoa(valNo)
		switch strings.ToUpper(action.Action) {
		case "PUT":
			put = append(put, attrib+"="+val)
			valLen += len(put[len(put)-1])
		case "DELETE":
			if action.Value.Code == ZERO {
				// Legacy DELETE without value = REMOVE attribute
				rem = append(rem, attrib)
				valLen += len(rem[len(rem)-1])
			} else {
				// Legacy DELETE with value = DELETE set :val
				del = append(del, attrib+" "+val)
				valLen += len(del[len(del)-1])
			}
		case "ADD":
			add = append(add, attrib+" "+val)
			valLen += len(add[len(add)-1])
		default:
			return fmt.Errorf("invalid legacy update action: %s", action.Action)
		}
		if action.Value.Code != ZERO {
			lu.Values[val] = action.Value
		}
	}

	var sb strings.Builder
	sb.Grow(valLen + (valNo * 2) + 22) // +2->", "  +22->"DELETE REMOVE SET ADD "
	if len(put) > 0 {
		sb.WriteString("SET " + strings.Join(put, ", ") + " ")
	}
	if len(add) > 0 {
		sb.WriteString("ADD " + strings.Join(add, ", ") + " ")
	}
	if len(del) > 0 {
		sb.WriteString("DELETE " + strings.Join(del, ", ") + " ")
	}
	if len(rem) > 0 {
		sb.WriteString("REMOVE " + strings.Join(rem, ", "))
	}

	lu.UpdateExpression = sb.String()

	// DDB doesn't allow empty maps for names or values
	if len(lu.Names) == 0 {
		lu.Names = nil
	}
	if len(lu.Values) == 0 {
		lu.Values = nil
	}

	return nil
}

type Expected struct {
	Value              Value
	Exists             *bool // default: true
	ComparisonOperator string
	AttributeValueList []Value
}

type LegacyCond struct {
	Expected            map[string]Expected `deep:"-"`
	Prefix              string              `deep:"-"`
	CondOp              string
	ConditionExpression string
	Names               map[string]string
	Values              Item
}

func (lc *LegacyCond) Translate() error {
	if lc.Names == nil {
		lc.Names = map[string]string{}
	}
	if lc.Values == nil {
		lc.Values = Item{}
	}
	if lc.Prefix == "" {
		lc.Prefix = "lc"
	}
	parts := make([]string, 0, len(lc.Expected))
	var aNo, valN int
	for attribName, e := range lc.Expected {
		if MustAlias(attribName) {
			aNo += 1
			alias := "#" + lc.Prefix + strconv.Itoa(aNo)
			lc.Names[alias] = attribName
			attribName = alias // use alias in expression
		}

		// One of three combination of values is valid:
		// 1. len(AVL) > 0 + CompOp
		// 2. Value + Exists=true (explicit or default)
		// 3. Exists=false (explicit)
		condCount := 0
		var condCmp, condEqValue, condNotExists bool
		if len(e.AttributeValueList) > 0 || e.ComparisonOperator != "" {
			condCmp = true
			condCount += 1
		}
		if !e.Value.IsZero() {
			condEqValue = true
			condCount += 1
		}
		if e.Exists != nil && *e.Exists == false {
			condNotExists = true
			condCount += 1
		}
		if condCount > 1 {
			return fmt.Errorf("%s: more than 1 condition", attribName)
		}

		if (e.Exists == nil || *e.Exists == true) && e.Value.IsZero() && !condCmp {
			// "Exists is true but there is no Value to check. (You  expect
			//  a value to exist, but don't specify what that value is.)"
			return fmt.Errorf("%s: invalid legacy condition: Exists=true without Value", attribName)
		}
		if (e.Exists != nil && *e.Exists == false) && !e.Value.IsZero() {
			// "Exists  is false but you also provide a Value . (You cannot
			//  expect an attribute to have a value, while  also  expecting
			//	it not to exist.)"
			return fmt.Errorf("%s: impossible legacy condition: Exists=false and value=Value", attribName)
		}

		// -- Valid, translate ----------------------------------------------

		// 3. Exists=false (explicit)
		if condNotExists {
			parts = append(parts, "attribute_not_exists("+attribName+")")
			continue
		}

		// 2. Value + Exists=true (explicit or default)
		if condEqValue {
			valN += 1
			val := fmt.Sprintf(":%s%d", lc.Prefix, valN)
			lc.Values[val] = e.Value
			parts = append(parts, attribName+" = "+val)
			continue
		}

		// 1. len(AVL) > 0 + CompOp
		o := strings.ToUpper(e.ComparisonOperator)
		op, ok := cmpOps[o]
		if ok {
			valid := snbTypes
			if op == "=" || op == "<>" {
				// EQ and NE support for all data types, including L and M
				valid = nil
			}
			if err := valueCount(e.AttributeValueList, 1, valid); err != nil {
				return fmt.Errorf("legacy %s: %s", o, err)
			}
			valN += 1
			val := fmt.Sprintf(":%s%d", lc.Prefix, valN)
			lc.Values[val] = e.AttributeValueList[0]
			parts = append(parts, attribName+" "+op+" "+val)
			continue
		}

		switch o {
		case "NOT_NULL":
			if err := valueCount(e.AttributeValueList, 0, nil); err != nil {
				return fmt.Errorf("legacy NOT_NULL: %s", err)
			}
			parts = append(parts, "attribute_exists("+attribName+")")
		case "NULL":
			if err := valueCount(e.AttributeValueList, 0, nil); err != nil {
				return fmt.Errorf("legacy NULL: %s", err)
			}
			parts = append(parts, "attribute_not_exists("+attribName+")")
		case "CONTAINS":
			if err := valueCount(e.AttributeValueList, 1, snbTypes); err != nil {
				return fmt.Errorf("legacy CONTAINS: %s", err)
			}
			valN += 1
			val := fmt.Sprintf(":%s%d", lc.Prefix, valN)
			lc.Values[val] = e.AttributeValueList[0]
			parts = append(parts, fmt.Sprintf("contains(%s, %s)", attribName, val))
		case "NOT_CONTAINS":
			if err := valueCount(e.AttributeValueList, 1, snbTypes); err != nil {
				return fmt.Errorf("legacy NOT_CONTAINS: %s", err)
			}
			valN += 1
			val := fmt.Sprintf(":%s%d", lc.Prefix, valN)
			lc.Values[val] = e.AttributeValueList[0]
			parts = append(parts, fmt.Sprintf("not contains(%s, %s)", attribName, val))
		case "BEGINS_WITH":
			if err := valueCount(e.AttributeValueList, 1, []Code{S, B}); err != nil {
				return fmt.Errorf("legacy BEGINS_WITH: %s", err)
			}
			valN += 1
			val := fmt.Sprintf(":%s%d", lc.Prefix, valN)
			lc.Values[val] = e.AttributeValueList[0]
			parts = append(parts, fmt.Sprintf("begins_with(%s, %s)", attribName, val))
		case "BETWEEN":
			if err := valueCount(e.AttributeValueList, 2, snbTypes); err != nil {
				return fmt.Errorf("legacy BETWEEN: %s", err)
			}
			valN += 1
			val1 := fmt.Sprintf(":%s%d", lc.Prefix, valN)
			lc.Values[val1] = e.AttributeValueList[0]
			valN += 1
			val2 := fmt.Sprintf(":%s%d", lc.Prefix, valN)
			lc.Values[val2] = e.AttributeValueList[1]
			parts = append(parts, fmt.Sprintf("%s between %s and %s", attribName, val1, val2))
		case "IN":
			if len(e.AttributeValueList) == 0 {
				return fmt.Errorf("legacy IN: AttributeValueList has no values, need at least 1 for IN operator")
			}
			if err := valueCount(e.AttributeValueList, len(e.AttributeValueList), snbTypes); err != nil {
				return fmt.Errorf("legacy IN: %s", err)
			}
			invals := make([]string, len(e.AttributeValueList))
			for i := range e.AttributeValueList {
				valN += 1
				val := fmt.Sprintf(":%s%d", lc.Prefix, valN)
				lc.Values[val] = e.AttributeValueList[i]
				invals[i] = val
			}
			parts = append(parts, fmt.Sprintf("%s in (%s)", attribName, strings.Join(invals, ", ")))
		default:
			return fmt.Errorf("invalid ComparisonOperator: %s", o)
		}
	}

	// DDB doesn't allow empty maps for names or values
	if len(lc.Names) == 0 {
		lc.Names = nil
	}
	if len(lc.Values) == 0 {
		lc.Values = nil
	}

	lc.ConditionExpression = strings.Join(parts, " "+lc.CondOp+" ")
	return nil
}

func valueCount(vals []Value, cnt int, validTypes []Code) error {
	if len(vals) != cnt {
		return fmt.Errorf("AttributeValueList has %d values, need %d", len(vals), cnt)
	}
	if validTypes == nil {
		return nil // pass, don't need to valid value type
	}

	seen := map[string]bool{}
	for i := range cnt {
		if !slices.Contains(validTypes, vals[i].Code) {
			return fmt.Errorf("invalid value type for AttributeValueList[%d]: %s", i, vals[i].Code)
		}
		seen[vals[i].Code.String()] = true
	}
	if len(seen) > 1 {
		return fmt.Errorf("mixed value types: %s", strings.Join(slices.Collect(maps.Keys(seen)), ", "))
	}

	return nil // pass
}

var cmpOps = map[string]string{
	"EQ": "=",
	"NE": "<>",
	"LE": "<=",
	"LT": "<",
	"GE": ">=",
	"GT": ">",
}

var snbTypes = []Code{S, N, B}

type LegacyAttributes struct {
	P     *string
	Names map[string]string
}

var _ NameValue = &LegacyAttributes{}

func (lt *LegacyAttributes) Name(t expr.Token) string { return RealName(t, lt.Names) }
func (lt *LegacyAttributes) Value(_ expr.Token) Value { return Zero }

func ToProjectionExpression(attribs []string, p *string, names map[string]string) error {
	if names == nil {
		panic("TranslateToProjectionExpression: nil names map")
	}
	n := 0
	for i := range attribs {
		n += len(attribs[i])
	}
	var sb strings.Builder
	sb.Grow(n + len(attribs) + 1)
	n = 1 // reuse for #aN aliases
	for i, a := range attribs {
		a := strings.TrimSpace(a)
		if MustAlias(a) {
			alias := "#a" + strconv.Itoa(n)
			names[alias] = a
			n += 1
			sb.WriteString(alias)
		} else {
			sb.WriteString(a)
		}
		if i < len(attribs)-1 {
			sb.WriteString(",")
		}
	}
	*p = sb.String()
	return nil
}
