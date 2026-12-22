// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

// Package ddb provides a DynamoDB client and core data structures for tables
// (Table), indexes (Index), items (Item), expressions (Expr), and all API I/O
// requests (GetItem, PutItem, and so on).
package ddb

import (
	"fmt"
	"strings"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

const (
	NONE        ReturnValue = 0
	ALL_OLD     ReturnValue = 1
	ALL_NEW     ReturnValue = 2
	UPDATED_OLD ReturnValue = 3
	UPDATED_NEW ReturnValue = 4
)

type ReturnValue byte

func (rv *ReturnValue) UnmarshalJSON(b []byte) error {
	switch strings.Trim(strings.ToUpper(string(b)), `"`) {
	case "", "NONE":
		*rv = NONE
	case "ALL_OLD":
		*rv = ALL_OLD
	case "ALL_NEW":
		*rv = ALL_NEW
	case "UPDATED_OLD":
		*rv = UPDATED_OLD
	case "UPDATED_NEW":
		*rv = UPDATED_NEW
	default:
		return fmt.Errorf("invalid ReturnValues: %s", b)
	}
	return nil
}

func ReturnValues(rv ReturnValue) types.ReturnValue {
	switch rv {
	case NONE:
		return types.ReturnValueNone
	case ALL_OLD:
		return types.ReturnValueAllOld
	case UPDATED_OLD:
		return types.ReturnValueUpdatedOld
	case ALL_NEW:
		return types.ReturnValueAllNew
	case UPDATED_NEW:
		return types.ReturnValueUpdatedNew
	}
	return types.ReturnValueNone
}

func ReturnValuesCCF(rv ReturnValue) types.ReturnValuesOnConditionCheckFailure {
	if rv == ReturnValue(ALL_OLD) {
		return types.ReturnValuesOnConditionCheckFailureAllOld
	}
	return types.ReturnValuesOnConditionCheckFailureNone
}

const (
	SELECT_ALL_ATTRIBUTES       = "ALL_ATTRIBUTES"
	SELECT_PROJECTED_ATTRIBUTES = "ALL_PROJECTED_ATTRIBUTES"
	SELECT_SPECIFIC_ATTRIBUTES  = "SPECIFIC_ATTRIBUTES"
	SELECT_COUNT                = "COUNT"
)

func SelectValues(s string) types.Select {
	switch strings.ToUpper(s) {
	case SELECT_ALL_ATTRIBUTES:
		return types.SelectAllAttributes
	case SELECT_PROJECTED_ATTRIBUTES:
		return types.SelectAllProjectedAttributes
	case SELECT_SPECIFIC_ATTRIBUTES:
		return types.SelectSpecificAttributes
	case SELECT_COUNT:
		return types.SelectCount
	}
	// With a projection expression, "all_attribs" isn't valid,
	// so this is the real default
	return ""
}

// nilstr returns nil if s is empty, else returns s. DDB *string parameters
// require nil not "".
func nilstr(s *string) *string {
	if *s == "" {
		return nil
	}
	return s
}

func str(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
