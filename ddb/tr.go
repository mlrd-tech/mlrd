// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package ddb

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/mlrd-tech/mlrd/expr"
)

type LegacyUpdateAction struct {
	Value  Value
	Action string
}

type LegacyUpdate struct {
	// Inputs
	Actions map[string]LegacyUpdateAction

	// Outputs - ExpressionAttribute*
	AttribNames  map[string]string
	AttribValues Item
}

func (lu LegacyUpdate) Translate() (string, error) {
	ops := make([]string, 0, len(lu.Actions))
	valN := 1
	for attrib, action := range lu.Actions {
		val := ":lv" + strconv.Itoa(valN)
		valN += 1

		switch strings.ToUpper(action.Action) {
		case "PUT":
			ops = append(ops, "SET "+attrib+" = "+val)
		case "DELETE":
			if action.Value.Code == ZERO {
				ops = append(ops, "REMOVE "+attrib)
				continue
			}
			ops = append(ops, "DELETE "+attrib+" "+val)
		case "ADD":
			ops = append(ops, "ADD "+attrib+" "+val)
		default:
			return "", fmt.Errorf("invalid legacy update action: %s", action.Action)
		}

		lu.AttribValues[val] = action.Value
	}
	return strings.Join(ops, ", "), nil
}

type Expected struct {
	Value              Value
	Exists             *bool // default: true
	ComparisonOperator string
	AttributeValueList []Value
}

type LegacyCond struct {
	Expected     map[string]Expected
	AttribNames  map[string]string
	AttribValues Item
	CondOp       string
}

func (lc LegacyCond) Translate() (string, error) {
	parts := make([]string, 0, len(lc.Expected))
	valN := 0
	for attribName, e := range lc.Expected {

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
			return "", fmt.Errorf("%s: more than 1 condition", attribName)
		}

		if (e.Exists == nil || *e.Exists == true) && e.Value.IsZero() && !condCmp {
			// "Exists is true but there is no Value to check. (You  expect
			//  a value to exist, but don't specify what that value is.)"
			return "", fmt.Errorf("%s: invalid legacy condition: Exists=true without Value", attribName)
		}
		if (e.Exists != nil && *e.Exists == false) && !e.Value.IsZero() {
			// "Exists  is false but you also provide a Value . (You cannot
			//  expect an attribute to have a value, while  also  expecting
			//	it not to exist.)"
			return "", fmt.Errorf("%s: impossible legacy condition: Exists=false and value=Value", attribName)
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
			val := fmt.Sprintf(":val%d", valN)
			lc.AttribValues[val] = e.Value
			parts = append(parts, attribName+" = "+val)
			continue
		}

		// 1. len(AVL) > 0 + CompOp
		o := strings.ToUpper(e.ComparisonOperator)
		op, ok := cmpOps[o]
		if ok {
			if err := valueCount(e.AttributeValueList, 1, N, o); err != nil {
				return "", err
			}
			valN += 1
			val := fmt.Sprintf(":val%d", valN)
			lc.AttribValues[val] = e.AttributeValueList[0]
			parts = append(parts, attribName+" "+op+" "+val)
			continue
		}

		switch o {
		case "NOT_NULL":
			if err := valueCount(e.AttributeValueList, 0, ZERO, o); err != nil {
				return "", err
			}
			parts = append(parts, "attribute_exists("+attribName+")")
		case "NULL":
			if err := valueCount(e.AttributeValueList, 0, ZERO, o); err != nil {
				return "", err
			}
			parts = append(parts, "attribute_not_exists("+attribName+")")
		case "CONTAINS":
			if err := valueCount(e.AttributeValueList, 1, ZERO, o); err != nil {
				return "", err
			}
			valN += 1
			val := fmt.Sprintf(":val%d", valN)
			lc.AttribValues[val] = e.AttributeValueList[0]
			parts = append(parts, fmt.Sprintf("contains(%s, %s)", attribName, val))
		case "NOT_CONTAINS":
			if err := valueCount(e.AttributeValueList, 1, ZERO, o); err != nil {
				return "", err
			}
			valN += 1
			val := fmt.Sprintf(":val%d", valN)
			lc.AttribValues[val] = e.AttributeValueList[0]
			parts = append(parts, fmt.Sprintf("not contains(%s, %s)", attribName, val))
		case "BEGINS_WITH":
			if err := valueCount(e.AttributeValueList, 1, ZERO, o); err != nil {
				return "", err
			}
			valN += 1
			val := fmt.Sprintf(":val%d", valN)
			lc.AttribValues[val] = e.AttributeValueList[0]
			parts = append(parts, fmt.Sprintf("begins_with(%s, %s)", attribName, val))
		case "BETWEEN":
			if err := valueCount(e.AttributeValueList, 2, ZERO, o); err != nil {
				return "", err
			}
			valN += 1
			val1 := fmt.Sprintf(":val%d", valN)
			lc.AttribValues[val1] = e.AttributeValueList[0]
			valN += 1
			val2 := fmt.Sprintf(":val%d", valN)
			lc.AttribValues[val2] = e.AttributeValueList[1]
			parts = append(parts, fmt.Sprintf("%s between %s and %s", attribName, val1, val2))
		case "IN":
			if len(e.AttributeValueList) == 0 {
				return "", fmt.Errorf("AttributeValueList has no values, need at least 1 for IN operator")
			}
			invals := make([]string, len(e.AttributeValueList))
			for i := range e.AttributeValueList {
				valN += 1
				val := fmt.Sprintf(":val%d", valN)
				lc.AttribValues[val] = e.AttributeValueList[i]
				invals[i] = val
			}
			parts = append(parts,
				fmt.Sprintf("%s in (%s)", attribName, strings.Join(invals, ", ")))
		default:
			return "", fmt.Errorf("invalid ComparisonOperator: %s", o)
		}
	}

	return strings.Join(parts, " "+lc.CondOp+" "), nil
}

func valueCount(vals []Value, cnt int, vt Code, op string) error {
	if len(vals) != cnt {
		return fmt.Errorf("AttributeValueList has %d values, only %d allowed with the %s operator", len(vals), cnt, op)
	}
	if vt == ZERO {
		return nil // pass, don't need to valid value type
	}

	for i := range cnt {
		if vals[i].Code != vt {
			return fmt.Errorf("AttributeValueList[%d] is type %s, must be type %s with the %s operator", i, vals[i].Code, vt, op)
		}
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
