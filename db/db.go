// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

// Package db provides lower-level mlrd database interfaces and functions.
// The conceptual stack is: sql.DB -> mlrd/db -> mlrd/store. As it's lower-
// level, this package handles differences between MySQL, Postgres, and other
// solutions mlrd might support.
package db

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/base64"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	dsndriver "github.com/go-mysql/hotswap-dsn-driver"
	"github.com/go-sql-driver/mysql"

	"github.com/mlrd-tech/mlrd/aws"
	"github.com/mlrd-tech/mlrd/ddb"
	"github.com/mlrd-tech/mlrd/ff"
	"github.com/mlrd-tech/mlrd/mlog"
	"github.com/mlrd-tech/mlrd/tls"
	"github.com/mlrd-tech/mlrd/util"
)

// PK is a primary key value: partition key and optional sort key. If PK[1] is
// is nil, the table doesn't have a sort key because sort key values cannot be
// NULL.
type PK = [2]any

// Table is a low-level descriptor for background work, never API/client work.
// (For the latter, config.Table and/or ddb.Table are used.) DataTable is the
// most important field: it'
type Table struct {
	DDB     string // API tableName for logging, not quoted or escaped
	Name    string // SQL table name, db-qualifed and ANSI-quoted
	PriCols string // "pk, ''" or "pk, sk"
	Pk      KeyColumn
	Sk      KeyColumn
}

func NewTable(dd ddb.Table, sql Node) Table {
	pk := KeyColumn{Name: "pk", Code: dd.PrimaryKey.PkCode}
	var sk KeyColumn
	var priCols string
	if dd.PrimaryKey.SortKey != "" {
		priCols = "pk, sk"
		sk = KeyColumn{Name: "sk", Code: dd.PrimaryKey.SkCode}
	} else {
		priCols = "pk, NULL" // NULL -> PK[1] = nil
	}

	// Database and table names cannot contain ", and caller should have called
	// ValidTableName first, so it's safe here to wrap in " without escaping "
	// because none should exist, but to prevent SQL injection...
	if !ddb.ValidTableName(sql.Db) || !ddb.ValidTableName(sql.TableName) {
		panic("NewTable: invalid db or table: " + sql.Db + " " + sql.TableName)
	}
	dataTable := "`" + sql.Db + "`.`" + sql.TableName + "`"

	return Table{
		DDB:     dd.TableName,
		Name:    dataTable,
		PriCols: priCols,
		Pk:      pk,
		Sk:      sk,
	}
}

func NewInternalTable(name string, tbl Table) Table {
	it := tbl // copy
	n := identSplit.FindStringIndex(tbl.Name)
	dot := n[0] + 1
	tblName := tbl.Name[dot+2 : len(tbl.Name)-1]
	it.Name = tbl.Name[0:dot+1] + "`_$" + name + `_` + tblName + "`"
	return it
}

func (tbl Table) String() string { return tbl.Name }
func (tbl Table) Database() string {
	n := identSplit.FindStringIndex(tbl.Name)
	dot := n[0] + 1
	return tbl.Name[:dot]
}

var (
	identEscape = strings.NewReplacer("`", "``")
	identSplit  = regexp.MustCompile("`.`")
)

func Ident(s string) string {
	return "`" + identEscape.Replace(s) + "`"
}

type KeyColumn struct {
	Name string   // literal, not quoted, for use as attribute alias
	Code ddb.Code // ZERO for sk when table doesn't have sk
	s    string
	n    ddb.Number
	b    []byte
}

var (
	_ sql.Scanner   = &KeyColumn{}
	_ driver.Valuer = &KeyColumn{}
)

func (k KeyColumn) New() KeyColumn {
	return KeyColumn{
		Name: k.Name,
		Code: k.Code,
	}
}

func (k *KeyColumn) Scan(src any) error {
	if src == nil || k.Code == ddb.ZERO {
		return nil
	}
	b, ok := src.([]byte)
	if !ok {
		return fmt.Errorf("not []byte (string)")
	}
	switch k.Code {
	case ddb.S:
		k.s = string(b)
	case ddb.N:
		var err error
		k.n, err = ddb.NewNumber(string(b))
		if err != nil {
			return err
		}
	case ddb.B:
		// Remember: "Reference types such as []byte are only valid until the
		// next call to Scan and should not be retained. [Underlying] memory
		// is owned by the driver. If retention is necessary, copy their values
		// before the next call to Scan Scanner values.
		// https://pkg.go.dev/database/sql#Scanner
		k.b = make([]byte, len(b))
		copy(k.b, b)
	}
	return nil
}

func (k *KeyColumn) Value() (driver.Value, error) {
	switch k.Code {
	case ddb.S:
		return k.s, nil
	case ddb.N:
		return k.n, nil
	case ddb.B:
		return k.b, nil
	}
	return nil, nil
}

func (k *KeyColumn) String() string {
	switch k.Code {
	case ddb.S:
		return k.s
	case ddb.N:
		return k.n.String()
	case ddb.B:
		return base64.StdEncoding.EncodeToString(k.b)
	}
	return ""
}

type A2K struct {
	Column string
	Code   ddb.Code
}

type Amap map[string]A2K

var _ ddb.Indexer = (Amap)(nil)

func (a Amap) Column(attrib string) (string, ddb.Code) {
	m := a[attrib]
	return m.Column, m.Code
}

// Index represents an SQL index for user-defined indexes (primary key and all
// secondary indexes) and most internal indexes (e.g. TTL index, but not index
// on column d). Except for the primary key, all column names  are ANSI-quoted
// and escaped for direct use in strings like "ORDER BY " + ASC.
type Index struct {
	Name       string   // PRIMARY | "_ISBN"
	PkCol      string   // pk      | "_ISBN"
	PkCode     ddb.Code // ddb.S   | ddb.S
	SkCol      string
	SkCode     ddb.Code
	ASC        string     // pk      | "_title"
	DESC       string     // pk DESC | "_title" DESC
	PrimaryKey *Index     // nil ? primary key : secondary index
	Idx        *ddb.Index // underlying index defintion
}

func NewIndex(name string, def *ddb.Index, pri *Index, prefix string, k2c Amap) (idx Index) {
	// Partition key
	if pri == nil {
		idx.Name = "PRIMARY"
		idx.PkCol = "pk"
	} else {
		idx.PrimaryKey = pri // secondary indexes need primary key for Walk
		idx.Name = Ident(prefix + name)
		idx.PkCol = Ident(prefix + def.PkName)
	}
	idx.Idx = def // underlying DDB index
	idx.PkCode = def.PkCode
	if k2c != nil {
		k2c[def.PkName] = A2K{
			Column: idx.PkCol,
			Code:   idx.PkCode,
		}
	}

	// Sort key (optional)
	if def.SkName != "" {
		if pri == nil {
			idx.SkCol = "sk"
		} else {
			idx.SkCol = Ident(prefix + def.SkName)
		}
		idx.SkCode = def.SkCode
		if k2c != nil {
			k2c[def.SkName] = A2K{
				Column: idx.SkCol,
				Code:   idx.SkCode,
			}
		}
	}

	// ORDER BY clauses
	if pri == nil {
		idx.ASC = "pk"
		idx.DESC = "pk DESC"
		if def.SkName != "" {
			idx.ASC += ", sk"
			idx.DESC += ", sk DESC"
		}
	} else {
		idx.ASC = fmt.Sprintf("%s", idx.PkCol)
		idx.DESC = fmt.Sprintf("%s DESC", idx.PkCol)
		if def.SkName != "" {
			idx.ASC += fmt.Sprintf(", %s", idx.SkCol)
			idx.DESC += fmt.Sprintf(", %s DESC", idx.SkCol)
		}
		idx.ASC += ", pk"
		idx.DESC += ", pk DESC"
		if pri.SkCol != "" {
			idx.ASC += ", sk"
			idx.DESC += ", sk DESC"
		}
	}

	return
}

func (idx *Index) Values(item ddb.Item, primary bool) []any {
	return idx.Idx.Values(item, primary)
}

func (idx *Index) Scanners() ([]string, []string, []KeyColumn) {
	n := 2
	if idx.PrimaryKey != nil {
		n = 4
	}
	attribs := make([]string, 0, n)
	cols := make([]string, 0, n)
	k := make([]KeyColumn, 0, n)
	k = append(k, KeyColumn{
		Name: idx.Idx.PkName,
		Code: idx.Idx.PkCode,
	})
	cols = append(cols, idx.PkCol)
	attribs = append(attribs, idx.Idx.PkName)
	if idx.SkCol != "" {
		k = append(k, KeyColumn{
			Name: idx.Idx.SkName,
			Code: idx.Idx.SkCode,
		})
		cols = append(cols, idx.SkCol)
		attribs = append(attribs, idx.Idx.SkName)
	}
	if n == 4 {
		pri := idx.PrimaryKey
		k = append(k, KeyColumn{
			Name: pri.Idx.PkName,
			Code: pri.Idx.PkCode,
		})
		cols = append(cols, pri.PkCol)
		attribs = append(attribs, pri.Idx.PkName)
		if pri.SkCol != "" {
			k = append(k, KeyColumn{
				Name: pri.Idx.SkName,
				Code: pri.Idx.SkCode,
			})
			cols = append(cols, pri.SkCol)
			attribs = append(attribs, pri.Idx.SkName)
		}
	}
	return attribs, cols, k
}

func (idx *Index) Walk(reverse bool) string {
	cmp := ">" // forward/ascending
	if reverse {
		cmp = "<" // reverse/descending
	}

	pri := idx.PrimaryKey
	if pri == nil { // this is primary key
		if idx.SkCol == "" {
			return "pk " + cmp + "?"
		}
		return "(pk=? AND sk" + cmp + "?) OR (pk" + cmp + "?)"
	}

	// ----------------------------------------------------------------------
	// Secondary index
	// ~~
	// ~~ CRITICAL
	// ~~
	// Secondary index are _not_ unique in DDB, so the whole primary key must
	// be included in the walk SQL (and returned with the items); anything
	// less is provably wrong.
	idxSk := !idx.SkCode.IsZero()
	priSk := !pri.SkCode.IsZero()
	switch {
	case idxSk && priSk:
		return fmt.Sprintf("(%s=? AND %s=? AND %s=? AND %s%s?) OR (%s=? AND %s=? AND %s%s?) OR (%s=? AND %s%s?) OR (%s%s?)",
			idx.PkCol, idx.SkCol, pri.PkCol, pri.SkCol, cmp,
			idx.PkCol, idx.SkCol, pri.PkCol, cmp,
			idx.PkCol, idx.SkCol, cmp,
			idx.PkCol, cmp,
		)
	case idxSk && !priSk:
		return fmt.Sprintf("(%s=? AND %s=? AND %s%s?) OR (%s=? AND %s%s?) OR (%s%s?)",
			idx.PkCol, idx.SkCol, pri.PkCol, cmp,
			idx.PkCol, idx.SkCol, cmp,
			idx.PkCol, cmp,
		)
	case !idxSk && priSk:
		return fmt.Sprintf("(%s=? AND %s=? AND %s%s?) OR (%s=? AND %s%s?) OR (%s%s?)",
			idx.PkCol, pri.PkCol, pri.SkCol, cmp,
			idx.PkCol, pri.PkCol, cmp,
			idx.PkCol, cmp,
		)
	case !idxSk && !priSk:
		return fmt.Sprintf("(%s=? AND %s%s?) OR (%s%s?)",
			idx.PkCol, pri.PkCol, cmp,
			idx.PkCol, cmp,
		)
	}

	panic("impossible secondary index walk")
}

// TableAdmin has elevated privileges to create or drop any table. It's used
// only for CreateTable and DeleteTable requests. Once created, table data
// access uses stricter privileges.
type TableAdmin interface {
	CreateTable(context.Context, *ddb.Table, *Node) error
	DropTable(context.Context, Table) error
}

// Controller handles control plane requests to modify an existing table and,
// on Init, ensures the table is valid (exist, columns, indexes, etc.). Init
// must return nil for the API to serve the table.
type Controller interface {
	Init(context.Context) error
	AddIndex(context.Context) error
	RemoveIndex(context.Context) error
}

const (
	MYSQL    = `mysql`
	POSTGRES = `postgres`
)

const (
	DEFAULT_DB       = "mlrd"
	DEFAULT_USER     = "mlrd"
	DEFAULT_HOST     = "127.0.0.1:3306"
	DEFAULT_MAX_CONN = 100
	DEFAULT_MAX_IDLE = 100
)

type Config struct {
	Node     `yaml:",inline"` // writer and reader if no replicas
	Replicas []Node           `yaml:",omitempty" json:",omitempty"`
	Sharded  bool
	Flags    ff.Subset      `yaml:"-" json:"-" deep:"-"`
	Options  map[string]any `yaml:",omitempty" json:",omitempty"`
}

func (c *Config) Finalize(tableName string, flags ff.Set) error {
	// Primary/source/writer node
	if err := c.Node.Finalize(tableName, flags); err != nil {
		return err
	}

	for i := range c.Replicas {
		if err := c.Replicas[i].Finalize(tableName, flags); err != nil {
			return err
		}
	}

	c.Flags = flags.Using(
		ff.SQL_CHECK_TABLE,
		ff.SQL_CREATE_TABLE,
		ff.SQL_CREATE_INDEXES,
		ff.SQL_INDEX_VISIBLE_WARN,
		ff.SQL_INDEX_INVISIBLE_WARN,
	)

	return nil
}

type Node struct {
	Username     string
	Hostname     string
	Password     util.HiddenString
	PasswordFile string `yaml:"password_file"`
	Socket       string
	Db           string
	TableName    string `yaml:"table_name"`
	Type         string
	TLS          tls.Config
	AWS          aws.RDS
	MaxConn      uint           `yaml:"max_conn"`
	MaxIdle      uint           `yaml:"max_conn_idle"`
	Flags        ff.Subset      `yaml:"-"          json:"-" deep:"-"`
	MySQL        map[string]any // MySQL-specific options
}

func (c *Node) Finalize(tableName string, flags ff.Set) error {
	util.SetEnvVars(c)
	util.SetEnvVars(&c.AWS)
	util.SetEnvVars(&c.TLS)

	if c.Hostname != "" && c.Socket != "" {
		return fmt.Errorf("sql.hostname and sql.socket are mutually exclusive (set one or the other)")
	}

	if c.AWS.IAMAuth == false && c.AWS.PasswordSecret == "" && c.PasswordFile == "" && c.Password == "" {
		return fmt.Errorf("no sql password source set")
	}

	// SQL table name defaults to DDB table name
	if c.TableName == "" {
		c.TableName = tableName
	}
	if c.TableName != "" && !ddb.ValidTableName(c.TableName) {
		return fmt.Errorf("invalid sql.table_name: %s", c.TableName)
	}

	if c.Username == "" {
		c.Username = DEFAULT_USER
	}

	if c.Db == "" {
		c.Db = DEFAULT_DB
	}
	if !ddb.ValidTableName(c.Db) {
		return fmt.Errorf("invalid sql.db: %s", c.Db)
	}

	if c.MaxConn == 0 {
		c.MaxConn = DEFAULT_MAX_CONN
	}
	if c.MaxIdle == 0 {
		c.MaxIdle = DEFAULT_MAX_IDLE
	}
	if c.MaxIdle > c.MaxConn {
		c.MaxIdle = c.MaxConn
	}

	if err := c.TLS.Finalize(); err != nil {
		return fmt.Errorf("sql.tls: %s", err)
	}

	if c.Type != "" {
		switch c.Type {
		case MYSQL, POSTGRES:
			// ok
		default:
			return fmt.Errorf("unknown db.Node type: %s", c.Type)
		}
	} else {
		// Try to autodetect node type
		switch {
		case strings.HasSuffix(c.Hostname, `:3306`), strings.Contains(c.Socket, `mysql`):
			c.Type = MYSQL
		case strings.HasSuffix(c.Hostname, `:5432`), strings.Contains(c.Socket, `postgres`):
			c.Type = POSTGRES
		default:
			return fmt.Errorf("cannot autodetect node type (MySQL or Postgres)")
		}
	}

	c.Flags = flags.Using(
		ff.MYSQL_TLS,
		ff.AWS_RDS_TLS,
	)

	return nil
}

var tlsNo = &atomic.Uint32{}

func init() {
	dsndriver.SetHotswapFunc(Repo.ReloadDSN)
}

type Credentials struct {
	Username string
	Password util.HiddenString
}

type CredentialFunc func(context.Context) (Credentials, error)

var (
	rdsAddr    = regexp.MustCompile(`rds\.amazonaws\.com(:\d+)?$`)
	portSuffix = regexp.MustCompile(`:\d+$`)
	sockets    = []string{
		"/tmp/mysql.sock",           // MySQL default
		"/var/lib/mysql/mysql.sock", // distro default
	}
)

type MySQLOptions struct {
	AllowNativePasswords bool
}

// Connect connects to the data table. This is the only method suitable for
// data access.
func Connect(cfg Node, tableName string) (*sql.DB, error) {
	return connect(cfg, tableName, true)
}

// ConnectAux creates an auxiliary to the table used for everything other than
// data access. The only difference with Connect is clientFoundRows=true is
// excluded on auxiliary connections because only data connections need that.
func ConnectAux(cfg Node, tableName string) (*sql.DB, error) {
	return connect(cfg, tableName, false) // clientFoundRows=false
}

func connect(cfg Node, tableName string, dataConn bool) (*sql.DB, error) {
	// ----------------------------------------------------------------------
	// TCP or Unix socket

	net := ""
	addr := ""
	if cfg.Socket != "" {
		net = "unix"
		addr = cfg.Socket
	} else if cfg.Hostname != "" {
		net = "tcp"
		addr = cfg.Hostname
	} else {
		mlog.Debug(mlog.INIT, tableName, "mysql: auto-detect")
		for _, s := range sockets {
			if !isSocket(s) {
				continue
			}
			net = "unix"
			addr = s
			break
		}
		if addr == "" {
			net = "tcp"
			addr = DEFAULT_HOST
		}
	}
	mlog.Debug(mlog.INIT, tableName, "mysql: %s:%s", net, addr)

	var hostname string
	if net == "tcp" {
		hostname = portSuffix.ReplaceAllString(addr, "")
	}

	// ----------------------------------------------------------------------
	// Pasword reload func

	// Create a callback that relaods the credentials based on its method.
	// The mysql-hotswap-dsn driver (below) calls this func when MySQL
	// returns an authentication error.
	reloadCreds, err := AutoCredentials(cfg)
	if err != nil {
		return nil, err
	}

	// Test the credentials reload func
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	credentials, err := reloadCreds(ctx)
	if err != nil {
		return nil, err
	}

	// Credentials are username:password--part of the DSN created below
	cred := credentials.Username
	if credentials.Password != "" {
		cred += ":" + string(credentials.Password)
	}

	// ----------------------------------------------------------------------
	// Load TLS

	// Go says "either ServerName or InsecureSkipVerify must be specified".
	// This is a pathological case: socket and TLS but no hostname to verify
	// and user didn't explicitly set skip-verify=true. So we set this latter
	// automatically because Go will certainly error if we don't.
	// Load and register TLS, if any
	extraParams := map[string]string{}
	if cfg.TLS.Set() {
		mlog.Debug(mlog.INIT, tableName, "mysql: TLS enabled")

		// Copy TlS config (struct is safe to shallow copy) because this
		// copy will persist in the reloadCreds anonymous func below.
		// The TLS config won't change, but the files it points to might
		// (e.g. same cert file name but new contents).
		tlsCfg := cfg.TLS // safe to copy
		if net == "unix" {
			tlsCfg.SkipVerify = true
		} else {
			tlsCfg.ServerName = portSuffix.ReplaceAllString(addr, "")
		}

		tlsConfig, err := tlsCfg.Load()
		if err != nil {
			return nil, err
		}

		// Register unique TLS config per node
		tlsName := fmt.Sprintf("mlrd%d", tlsNo.Add(1))
		mysql.RegisterTLSConfig(tlsName, tlsConfig)
		extraParams["tls"] = tlsName

		// TLS is configured, so make sure we reload it when the credentials
		// are reloaded in case it was changed
		f := reloadCreds
		reloadCreds = func(ctx context.Context) (Credentials, error) {
			creds, err := f(ctx)
			if err != nil {
				return creds, err
			}
			// If TLS reload fails, ignore and return new creds. If new TLS
			// is really needed, conn will fails with some kind of TLS error
			// and this func will be called again
			tlsConfig, err := tlsCfg.Load()
			if err != nil {
				mlog.Error(mlog.SQL, tableName, "TLS reload failed: %v", err)
			} else {
				mysql.RegisterTLSConfig(tlsName, tlsConfig)
			}
			return creds, nil
		}
	} else if rdsAddr.MatchString(addr) && cfg.Flags.Enabled(ff.AWS_RDS_TLS) {
		mlog.Debug(mlog.INIT, tableName, "mysql: RDS TLS")
		aws.RegisterRDSCA() // safe to call multiple times
		extraParams["tls"] = "rds"
	} else if cfg.Flags.Enabled(ff.MYSQL_TLS) && net == "tcp" {
		if hostname != "localhost" && hostname != "127.0.0.1" && hostname != "127.1" {
			extraParams["tls"] = "true"
		}
	}

	var opts MySQLOptions
	if err := util.ToStruct(cfg.MySQL, &opts); err != nil {
		return nil, err
	}

	// ----------------------------------------------------------------------
	// Create DSN and *sql.DB

	dsnCfg := mysql.Config{
		User:   credentials.Username,
		Passwd: string(credentials.Password),
		Net:    net,
		Addr:   addr,
		DBName: cfg.Db,

		AllowCleartextPasswords: cfg.AWS.IAMAuth, // IAM requires; auth token is encrypted
		AllowNativePasswords:    opts.AllowNativePasswords,
		ClientFoundRows:         dataConn,
		InterpolateParams:       true,
		MultiStatements:         true, // needed for MEWL; see store.Tx
		ParseTime:               true,
		Params: map[string]string{
			"transaction_isolation":    "'READ-COMMITTED'",
			"innodb_lock_wait_timeout": "2",
			"charset":                  "utf8mb4",
			"collation_connection":     "utf8mb4_0900_bin",
			"sql_mode":                 "'ONLY_FULL_GROUP_BY,STRICT_TRANS_TABLES,NO_ZERO_IN_DATE,NO_ZERO_DATE,ERROR_FOR_DIVISION_BY_ZERO,NO_ENGINE_SUBSTITUTION'",
		},
	}
	maps.Copy(dsnCfg.Params, extraParams)

	dsn := dsnCfg.FormatDSN()
	mlog.Info(mlog.INIT, tableName, "MySQL: %s", RedactedDSN(dsn))
	db, err := sql.Open("mysql-hotswap-dsn", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(int(cfg.MaxConn))
	db.SetMaxIdleConns(int(cfg.MaxIdle))

	// Test real connect (db.Open does not connect)
	ctx2, cancel2 := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel2()
	if err := db.PingContext(ctx2); err != nil {
		return nil, err
	}

	// ----------------------------------------------------------------------
	// Valid db/DSN, do not return error past here

	// Now that DSN/DB is valid, register the credential reload func.
	// Don't do this earlier becuase there's no way to unregister it.
	Repo.Add(addr, reloadCreds)

	return db, nil
}

// Credentials creates a credentials reload function (callback) based on the
// configured credential method. This function is used by the mysql-hotswap-dsn
// driver (see reload_password.go). For a consistent abstraction, all
// credentials are fetched via a reload func, even a static credential.
func AutoCredentials(cfg Node) (CredentialFunc, error) {
	// Amazon IAM auth token (valid 15 min)
	if cfg.AWS.IAMAuth {
		awscfg, err := cfg.AWS.Config(context.Background(), cfg.Hostname)
		if err != nil {
			return nil, err
		}
		token := aws.NewAuthToken(cfg.Username, cfg.Hostname, awscfg)
		return func(ctx context.Context) (Credentials, error) {
			passwd, err := token.Password(ctx)
			if err != nil {
				return Credentials{}, err
			}
			return Credentials{
				Password: util.HiddenString(passwd),
				Username: cfg.Username,
			}, nil
		}, nil
	}

	// Amazon Secrets Manager, could be rotated
	if cfg.AWS.PasswordSecret != "" {
		awscfg, err := cfg.AWS.Config(context.Background(), cfg.Hostname)
		if err != nil {
			return nil, err
		}
		secret := aws.NewSecret(cfg.AWS.PasswordSecret, awscfg)
		return func(ctx context.Context) (Credentials, error) {
			passwd, err := secret.Password(ctx)
			if err != nil {
				return Credentials{}, err
			}
			return Credentials{
				Password: util.HiddenString(passwd),
				Username: cfg.Username,
			}, nil
		}, nil
	}

	// Password file, could be "rotated" (new password written to file)
	if cfg.PasswordFile != "" {
		return func(context.Context) (Credentials, error) {
			bytes, err := os.ReadFile(cfg.PasswordFile)
			if err != nil {
				return Credentials{}, err
			}
			return Credentials{
				Password: util.HiddenString(string(bytes)),
				Username: cfg.Username,
			}, err
		}, nil
	}

	// Static password, not rotated
	if cfg.Password != "" {
		return func(context.Context) (Credentials, error) {
			return Credentials{Password: cfg.Password, Username: cfg.Username}, nil
		}, nil
	}

	panic("no password method")
}

func isSocket(file string) bool {
	fi, err := os.Stat(file)
	if err != nil {
		return false
	}
	return fi.Mode()&fs.ModeSocket != 0
}

func RedactedDSN(dsn string) string {
	c, _ := mysql.ParseDSN(dsn) // ignoring err
	return fmt.Sprintf("%s@%s(%s)?tls=%s",
		c.User, c.Net, c.Addr, c.TLSConfig)
}

// --------------------------------------------------------------------------
// DSN repo for hotswap
// --------------------------------------------------------------------------

type repo struct {
	m *sync.Map
}

var Repo = &repo{
	m: &sync.Map{},
}

func (r *repo) Add(addr string, f CredentialFunc) error {
	r.m.Store(addr, f)
	return nil
}

func (r *repo) ReloadDSN(ctx context.Context, currentDSN string) string {
	// Only return new DSN on success and credentials are different.
	// Else, return an empty string which makes the hotswap driver return
	// the original driver error, i.e. it's like this func was never called.
	// Only when this func returns a non-empty string does the hotswap driver
	// use it to swap out the low-level MySQL connection.

	// L.Debug("reloading %s", RedactedDSN(currentDSN))

	cfg, err := mysql.ParseDSN(currentDSN)
	if err != nil {
		// L.Debug("error parsing DSN %s: %s", currentDSN, err)
		return ""
	}

	f, ok := r.m.Load(cfg.Addr)
	if !ok {
		// L.Debug("no credential func for %s", cfg.Addr)
		return ""
	}

	newCred, err := f.(CredentialFunc)(ctx)
	if err != nil {
		return ""
	}

	if cfg.Passwd == string(newCred.Password) && cfg.User == newCred.Username {
		// L.Debug("credentials have not changed")
		return ""
	}

	cfg.Passwd = string(newCred.Password)
	cfg.User = newCred.Username
	newDSN := cfg.FormatDSN()
	// L.Debug("credentials reloaded; new DSN: %s", RedactedDSN(newDSN))
	return newDSN
}
