// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

// Package util provides utility types and functions that don't fit elsewhere.
package util

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"reflect"
	"regexp"
	"time"

	"gopkg.in/yaml.v3"
)

type Duration struct {
	S string
	D time.Duration
}

func (d *Duration) Default(s string) {
	var err error
	d.D, err = time.ParseDuration(s)
	if err != nil {
		panic("invalid default Duration: " + s)
	}
	d.S = s
}

func (d *Duration) UnmarshalYAML(y *yaml.Node) error {
	return d.unmarshal(y.Value)
}

func (d *Duration) JSONUnmarshal(b []byte) error {
	return d.unmarshal(string(b))
}

func (d *Duration) unmarshal(s string) error {
	d.S = s
	if d.S == "" || d.S == "0" {
		d.D = 0
	}
	var err error
	d.D, err = time.ParseDuration(d.S)
	return err
}

func (d *Duration) MarshalYAML() (any, error) {
	return d.S, nil
}

func (d *Duration) JSONMarshal() []byte {
	return []byte(d.S)
}

// --------------------------------------------------------------------------

var EnvVar = regexp.MustCompile(`^\$\{\w+\}$`)

// SetEnvVars replaces "${FOO}" in top-level string and []string fields with
// env var $FOO unless the field has tag env:"-".
func SetEnvVars(s any) { // @AI
	// Must be a pointer to a struct
	v := reflect.ValueOf(s)
	if v.Kind() != reflect.Pointer {
		return
	}
	v = v.Elem()
	if v.Kind() != reflect.Struct {
		return
	}

	t := v.Type()
	for i := range v.NumField() {
		field := v.Field(i)
		fieldType := t.Field(i)

		// Skip if field has env:"-" tag
		if tag := fieldType.Tag.Get("env"); tag == "-" {
			continue
		}

		if field.Kind() == reflect.Slice && field.Type().Elem().Kind() == reflect.String {
			// Process []string fields
			for j := range field.Len() {
				elem := field.Index(j)
				val := elem.String()
				if !EnvVar.MatchString(val) {
					continue
				}
				// Extract env var and set field value
				varName := val[2 : len(val)-1]
				elem.SetString(os.Getenv(varName))
			}
			continue
		}

		// Only process string fields
		if field.Kind() != reflect.String {
			continue
		}

		// Check if field value matches ${WORD} and field can be set
		val := field.String()
		if !EnvVar.MatchString(val) || !field.CanSet() {
			continue
		}

		// Extract env var and set field value
		varName := val[2 : len(val)-1]
		field.SetString(os.Getenv(varName))
	}
}

// HiddenString prints and marshals as an empty string unless it's an env var
// matching /^\${\w+}$/ (e.g. "${PASSWD}") or a file. To assign the real value,
// it must be explicitly cast like passwd := string(HiddenString).
type HiddenString string

func (s HiddenString) String() string { return "" }

func (s HiddenString) MarshalJSON() ([]byte, error) {
	if EnvVar.MatchString(string(s)) || FileExists(string(s)) {
		return json.Marshal(string(s))
	}
	return []byte(`""`), nil
}

func (s HiddenString) MarshalYAML() (any, error) {
	if EnvVar.MatchString(string(s)) || FileExists(string(s)) {
		return string(s), nil
	}
	return "", nil
}

// ToStruct copies values from generic map v to struct s follow its types.
// For example, if v[Foo]=4 tnen copy to s.Foo as its field type. If the
// type is wrong in the generic map (e.g. "4" instead of 4), an error is
// returned. Keys in v and field names in s are case-sensitive. s must be
// a pointer to a struct.
func ToStruct(v map[string]any, s any) error { // @AI
	if len(v) == 0 {
		return nil
	}
	rv := reflect.ValueOf(s)
	if rv.Kind() != reflect.Pointer || rv.IsNil() || rv.Elem().Kind() != reflect.Struct {
		return fmt.Errorf("ToStruct: s must be a non-nil pointer to a struct, got %T", s)
	}
	dst := rv.Elem()
	t := dst.Type()
	for i := range dst.NumField() {
		ft := t.Field(i)
		if !ft.IsExported() {
			continue
		}
		val, ok := v[ft.Name]
		if !ok {
			continue
		}
		if err := setValue(dst.Field(i), val, ft.Name); err != nil {
			return err
		}
	}
	return nil
}

// setValue sets scalar (bool, string, int, uint, float) and slice values only.
func setValue(dst reflect.Value, src any, path string) error { // @AI
	if src == nil {
		dst.SetZero()
		return nil
	}
	sv := reflect.ValueOf(src)
	bad := func() error {
		return fmt.Errorf("%s: cannot use %T as %s", path, src, dst.Type())
	}

	switch dst.Kind() {
	case reflect.Slice:
		if sv.Kind() != reflect.Slice && sv.Kind() != reflect.Array {
			return bad()
		}
		out := reflect.MakeSlice(dst.Type(), sv.Len(), sv.Len())
		for i := range sv.Len() {
			if err := setValue(out.Index(i), sv.Index(i).Interface(), fmt.Sprintf("%s[%d]", path, i)); err != nil {
				return err
			}
		}
		dst.Set(out)

	case reflect.Bool:
		if sv.Kind() != reflect.Bool {
			return bad()
		}
		dst.SetBool(sv.Bool())

	case reflect.String:
		if sv.Kind() != reflect.String {
			return bad()
		}
		dst.SetString(sv.String())

	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		var n int64
		switch {
		case sv.CanInt():
			n = sv.Int()
		case sv.CanUint():
			u := sv.Uint()
			if u > math.MaxInt64 {
				return fmt.Errorf("%s: %d overflows %s", path, u, dst.Type())
			}
			n = int64(u)
		case sv.CanFloat():
			f := sv.Float()
			if f != math.Trunc(f) || f < -(1<<63) || f >= 1<<63 {
				return fmt.Errorf("%s: %v is not an integer representable as %s", path, f, dst.Type())
			}
			n = int64(f)
		default:
			return bad()
		}
		if dst.OverflowInt(n) {
			return fmt.Errorf("%s: %d overflows %s", path, n, dst.Type())
		}
		dst.SetInt(n)

	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		var n uint64
		switch {
		case sv.CanUint():
			n = sv.Uint()
		case sv.CanInt():
			i := sv.Int()
			if i < 0 {
				return fmt.Errorf("%s: %d overflows %s", path, i, dst.Type())
			}
			n = uint64(i)
		case sv.CanFloat():
			f := sv.Float()
			if f != math.Trunc(f) || f < 0 || f >= 1<<64 {
				return fmt.Errorf("%s: %v is not an integer representable as %s", path, f, dst.Type())
			}
			n = uint64(f)
		default:
			return bad()
		}
		if dst.OverflowUint(n) {
			return fmt.Errorf("%s: %d overflows %s", path, n, dst.Type())
		}
		dst.SetUint(n)

	case reflect.Float32, reflect.Float64:
		var f float64
		switch {
		case sv.CanFloat():
			f = sv.Float()
		case sv.CanInt():
			f = float64(sv.Int())
		case sv.CanUint():
			f = float64(sv.Uint())
		default:
			return bad()
		}
		if dst.OverflowFloat(f) {
			return fmt.Errorf("%s: %v overflows %s", path, f, dst.Type())
		}
		dst.SetFloat(f)

	default:
		return bad()
	}
	return nil
}

func FileExists(filePath string) bool {
	_, err := os.Stat(filePath)
	return err == nil
}
