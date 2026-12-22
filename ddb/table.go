// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package ddb

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/mlrd-tech/mlrd/aws"
	"github.com/mlrd-tech/mlrd/ff"
	"github.com/mlrd-tech/mlrd/mlog"
	"github.com/mlrd-tech/mlrd/util"
)

var notTableNameChars = regexp.MustCompile(`[^a-zA-Z0-9_.-]`)

func ValidTableName(s string) bool {
	if len(s) < 3 || len(s) > 255 || notTableNameChars.MatchString(s) {
		return false
	}
	return true
}

// Table is the required `ddb` section of a table config file. TableName
// (ddb.table_name) is required. If that's all that's set, mlrd executes
// DescribeTable to fill in the rest. However, it's better to explicitly
// define the table primary key, indexes, and optional TTL attribute.
type Table struct {
	TableName  string            `yaml:"table_name"` // data table name
	PrimaryKey *Index            `yaml:"primary_key"`
	Indexes    map[string]*Index // GSI/LSI
	TTL        string            // attribute name
	AWS        aws.Account
	KeyCodes   map[string]Code `yaml:"-" json:"-"`
	redactKeys bool
}

func (t *Table) Finalize(flags ff.Set) error {
	util.SetEnvVars(t)
	util.SetEnvVars(&t.AWS)

	if t.TableName == "" {
		return fmt.Errorf("ddb.table_name not set")
	}

	t.KeyCodes = map[string]Code{}

	// If no primary key and no indexes, then auto-build the table in
	// Client.Init by getting DescribeTable from DDB
	pri := t.PrimaryKey
	if pri == nil || pri.PartitionKey == "" {
		mlog.Debug(mlog.INIT, t.TableName, "pk auto")
		return nil // @todo this is too silent if not expecting auto table
	}
	if err := pri.Parse("", nil); err != nil {
		return fmt.Errorf("invalid ddb.primary_key: %v", err)
	}
	t.KeyCodes[pri.PkName] = pri.PkCode
	if pri.SkName != "" {
		t.KeyCodes[pri.SkName] = pri.SkCode
	}
	if err := validateIndexAttribs(pri, flags); err != nil {
		return err
	}

	for name, idx := range t.Indexes {
		if !ValidTableName(name) {
			return fmt.Errorf("invalid index name: %s", name)
		}
		if err := idx.Parse(name, pri); err != nil {
			return fmt.Errorf("invalid secondary index: %v", err)
		}
		t.Indexes[name] = idx
		t.KeyCodes[idx.PkName] = idx.PkCode
		if idx.SkName != "" {
			t.KeyCodes[idx.SkName] = idx.SkCode
		}
		if err := validateIndexAttribs(idx, flags); err != nil {
			return err
		}
	}

	// Inject $ttl col/index after normal ^ validation because $ttl is not a
	// valid DDB index name, which is fine because it's internal only
	if t.TTL != "" {
		if t.Indexes == nil {
			t.Indexes = map[string]*Index{}
		}
		idx := &Index{PartitionKey: "N," + t.TTL, Internal: true}
		if err := idx.Parse("ttl", pri); err != nil {
			return fmt.Errorf("invalid $ttl index: %v", err)
		}
		// DDB index names can't have $ so this prevents name collision
		// with a user-defined index named "ttl".
		t.Indexes["$ttl"] = idx
	}

	t.redactKeys = flags.Enabled(ff.LOG_KEY_REDACTION)

	return nil
}

func (t *Table) PrimaryKeyClause() string {
	if t.PrimaryKey.haveSk {
		return "(pk=? AND sk=? AND d IS NULL)"
	}
	return "(pk=? AND d IS NULL)"
}

func (t *Table) PrimaryKeyClauseAny() string {
	if t.PrimaryKey.haveSk {
		return "(pk=? AND sk=?)"
	}
	return "pk=?"
}

func (t *Table) KeyParts() int {
	if t.PrimaryKey.haveSk {
		return 2
	}
	return 1
}

func (t *Table) PrimaryKeyColumns() (string, string) {
	if t.PrimaryKey.haveSk {
		return "pk, sk", "?, ?"
	}
	return "pk", "?"
}

func (t *Table) PrimaryKeyValues(item Item) []any {
	if t.PrimaryKey.haveSk {
		return []any{
			item[t.PrimaryKey.PkName].Data,
			item[t.PrimaryKey.SkName].Data,
		}
	}
	return []any{
		item[t.PrimaryKey.PkName].Data,
	}
}

// Same returns true if a and b have the same primary key values. It checks
// only primary key values.
func (t *Table) Same(a, b Item) bool {
	ival := a[t.PrimaryKey.PkName]
	jval := b[t.PrimaryKey.PkName]
	if !ival.Same(jval) {
		return false // pri pk not equal
	}
	if t.PrimaryKey.haveSk {
		ival = a[t.PrimaryKey.SkName]
		jval = b[t.PrimaryKey.SkName]
		if !ival.Same(jval) {
			return false // pri sk not equal
		}
	}
	return true
}

func validateIndexAttribs(idx *Index, flags ff.Set) error {
	inSpace := func(s string) bool {
		return strings.TrimSpace(s) != s
	}
	if inSpace(idx.PkName) {
		return fmt.Errorf("partition key has leading or trailing space: '%s'", idx.PkName)
	}
	if idx.SkName != "" {
		if inSpace(idx.SkName) {
			return fmt.Errorf("sort key has leading or trailing space: '%s'", idx.SkName)
		}
	}
	return nil
}

func (t *Table) PrintKey(item Item) string {
	if t.redactKeys {
		return "[KEY REDACTED]"
	}
	return fmt.Sprint(t.PrimaryKey.AsKey(item))
}

// --------------------------------------------------------------------------

type Indexer interface {
	Column(attrib string) (string, Code)
}

// ParseKey parses a key definition from a config file like "S,Title".
func ParseKey(k string) (Code, string, error) {
	v := strings.SplitN(k, ",", 2)
	if len(v) != 2 {
		return ZERO, "", fmt.Errorf("%d parts (split on comma), expected 2: attribute name and type", len(v))
	}

	if v[0] != "S" && v[0] != "N" && v[0] != "B" {
		return ZERO, "", fmt.Errorf("invalid type: %s; indexes must be S, N, or B", v[0])
	}

	if v[1] == "" {
		return ZERO, "", fmt.Errorf("no attribute (no 2nd value after comma)")
	}

	return NewCode(v[0]), v[1], nil
}

const (
	INDEX_PROJECT_ALL      = `ALL`
	INDEX_PROJECT_KEYS     = `KEYS_ONLY`
	INDEX_PROJECT_INCLUDED = `INCLUDE`
)

type Index struct {
	PartitionKey string   `yaml:"partition_key"` // "S,Artist"
	SortKey      string   `yaml:"sort_key"`      // "S,Title"
	Project      string   `yaml:"project" json:",omitempty"`
	Include      []string `yaml:"include" json:",omitempty"` // attributes
	// --
	PkName     string      `yaml:"-" json:"-"` // Artist
	SkName     string      `yaml:"-" json:"-"` // Title
	Projection *Projection `yaml:"-" json:"-" deep:"-"`
	primary    *Index      `yaml:"-" json:"-" deep:"-"`
	// --
	PkCode   Code `yaml:"-" json:"-"`
	SkCode   Code `yaml:"-" json:"-"`
	haveSk   bool `yaml:"-" json:"-"`
	parsed   bool `yaml:"-" json:"-"`
	Internal bool `yaml:"-" json:"-"`
}

type KeyAttribute struct {
	Name string
	Type Code
	Col  string
}

func (idx *Index) Parse(name string, pri *Index) error {
	if idx.parsed {
		return nil
	}

	if idx.PartitionKey == "" {
		return fmt.Errorf("no partition key")
	}

	var err error
	idx.PkCode, idx.PkName, err = ParseKey(idx.PartitionKey)
	if err != nil {
		return fmt.Errorf("invalid partition key: %s: %s", idx.PartitionKey, err)
	}

	if idx.SortKey != "" {
		idx.haveSk = true
		idx.SkCode, idx.SkName, err = ParseKey(idx.SortKey)
		if err != nil {
			return fmt.Errorf("invalid sort key: %s: %s", idx.SortKey, err)
		}
	}

	if idx.PkName == idx.SkName {
		return fmt.Errorf("partition key and sort key cannot be same attribute name")
	}

	if pri == nil { // primary key
		if len(idx.Include) > 0 {
			return fmt.Errorf("primary key cannot include additional attributes")
		}

		var cols string
		if idx.haveSk {
			cols = "pk, sk"
		} else {
			cols = idx.PkName
			cols = "pk"
		}
		p, _, err := NewProjection(&cols, nil, nil)
		if err != nil {
			return fmt.Errorf("NewProjection: %s", err)
		}
		p.Index = idx
		idx.Projection = p
		idx.parsed = true
		return nil
	}

	// ----------------------------------------------------------------------
	// Secondary index (GSI/LSI)

	// Secondary indexes always include the primary key because the former
	// aren't unique so the primary key creates pagination breaks between
	// duplicate secondary index values
	idx.primary = pri

	// Build index projections: KEYS_ONLY and INCLUDE. ALL doesn't need to
	// be built because it's equivalent to scanning the primary key. Used by
	// Scan/Query in combination with Select (e.g. ALL_PROJECTED_ATTRIBUTES).
	switch strings.ToUpper(idx.Project) {
	case "":
		idx.Project = INDEX_PROJECT_ALL
	case INDEX_PROJECT_ALL, INDEX_PROJECT_KEYS:
		if len(idx.Include) != 0 {
			return fmt.Errorf("included non-key attributes requires INCLUDE projection")
		}
	case INDEX_PROJECT_INCLUDED:
		if len(idx.Include) == 0 {
			return fmt.Errorf("index project INCLUDE list empty")
		}
		seen := map[string]bool{}
		for _, a := range idx.Include {
			if seen[a] {
				return fmt.Errorf("duplicate INCLUDE attribute: %s", a)
			}
			seen[a] = true
		}
	default:
		return fmt.Errorf("invalid index project: %s", idx.Project)
	}

	// Below, NewProjection uses attribs (2nd arg) which is normally legacy
	// AttributesToGet but exploited here for the fact that it treats each
	// value as a literal attribute so "a.b" is literal not a nested path
	// whereas in a ProjectionExpression "a.b" would be a nested path (user
	// would have to pass an #alias to make "a.b" literal in an expression).
	attribs := []string{}
	add := func(name string) {
		if name != "" && !slices.Contains(attribs, name) {
			attribs = append(attribs, name)
		}
	}
	add(idx.PkName)
	add(idx.SkName)
	add(pri.PkName) // secondary indexes always include the primary key
	add(pri.SkName)
	if len(idx.Include) > 0 {
		for _, attrib := range idx.Include {
			add(attrib)
		}
	}
	p, _, err := NewProjection(nil, attribs, nil)
	if err != nil {
		return fmt.Errorf("NewProjection: %s", err)
	}
	p.Index = idx
	idx.Projection = p

	idx.parsed = true
	return nil
}

// HasValues returns true if the item has values for the index partition and
// sort keys that are the correct type and non-empty. All data requests call
// this method because all indexes are structured (attribute name, data type,
// and non-empty value) and must be used accordingly.
func (idx *Index) HasValues(item Item) bool {
	pkVal, pk := item[idx.PkName]
	if !pk || pkVal.Code != idx.PkCode {
		return false
	}
	if pkVal.Empty() {
		return false
	}
	if idx.haveSk {
		skVal, sk := item[idx.SkName]
		if !sk || skVal.Code != idx.SkCode {
			return false
		}
		if skVal.Empty() {
			return false
		}
	}
	return true
}

func (idx *Index) Values(item Item, primary bool) []any {
	// Just this idx OR this index is primary
	if !primary || idx.primary == nil {
		if !idx.haveSk {
			return []any{
				item[idx.PkName].Data,
			}
		}

		if idx.haveSk {
			return []any{
				item[idx.PkName].Data,
				item[idx.SkName].Data,
				// OR
				item[idx.PkName].Data,
			}
		}
	}

	// Secondary index + primary key values
	pri := idx.primary

	if !idx.haveSk {
		if !pri.haveSk {
			return []any{
				item[idx.PkName].Data,
				item[pri.PkName].Data,
				// OR
				item[idx.PkName].Data,
			}
		}
		return []any{
			item[idx.PkName].Data,
			item[pri.PkName].Data,
			item[pri.SkName].Data,
			// OR
			item[idx.PkName].Data,
			item[pri.PkName].Data,
			// OR
			item[idx.PkName].Data,
		}
	}

	if !pri.haveSk {
		return []any{
			item[idx.PkName].Data,
			item[idx.SkName].Data,
			item[pri.PkName].Data,
			// OR
			item[idx.PkName].Data,
			item[idx.SkName].Data,
			// OR
			item[idx.PkName].Data,
		}
	}

	return []any{
		item[idx.PkName].Data,
		item[idx.SkName].Data,
		item[pri.PkName].Data,
		item[pri.SkName].Data,
		// OR
		item[idx.PkName].Data,
		item[idx.SkName].Data,
		item[pri.PkName].Data,
		// OR
		item[idx.PkName].Data,
		item[idx.SkName].Data,
		// OR
		item[idx.PkName].Data,
	}
}

func (idx *Index) AsKey(item Item) Item {
	k := Item{
		idx.PkName: item[idx.PkName],
	}
	if idx.haveSk {
		k[idx.SkName] = item[idx.SkName]
	}
	if pri := idx.primary; pri != nil {
		k[pri.PkName] = item[pri.PkName]
		if pri.haveSk {
			k[pri.SkName] = item[pri.SkName]
		}
	}
	return k
}

func (idx *Index) ToKey(pk, sk any) Item {
	var key Item
	if b, ok := pk.([]byte); ok {
		key = Item{
			idx.PkName: Value{idx.PkCode, string(b)},
		}
	} else {
		key = Item{
			idx.PkName: Value{idx.PkCode, pk},
		}
	}
	if idx.haveSk {
		if b, ok := sk.([]byte); ok {
			key[idx.SkName] = Value{idx.SkCode, string(b)}
		} else {
			key[idx.SkName] = Value{idx.SkCode, sk}
		}
	}
	return key
}
