// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package db

import (
	"context"
	"database/sql"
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

type Config struct {
	Node     `yaml:",inline"` // writer and reader if no replicas
	Replicas []Node           `yaml:",omitempty" json:",omitempty"`
	Sharded  bool
	Flags    ff.Subset      `yaml:"-" json:"-" deep:"-"`
	Options  map[string]any `yaml:",omitempty" json:",omitempty"`
	Checked  bool
}

func (c *Config) Finalize(tableName string, flags ff.Set) error {
	// Primary/source/writer node
	if err := c.Node.Finalize(tableName, flags); err != nil {
		return err
	}

	for i := range c.Replicas {
		if err := c.Replicas[i].Finalize(tableName, flags); err != nil {
			return fmt.Errorf("replica[%d]: %s", i, err)
		}
	}

	c.Flags = flags.Using(
		ff.SQL_CHECK_TABLE,
		ff.SQL_CHECK_INDEXES,
		ff.SQL_CREATE_TABLE,
		ff.SQL_CREATE_INDEXES,
		ff.SQL_INDEX_VISIBLE_WARN,
		ff.SQL_INDEX_INVISIBLE_WARN,
		ff.SAFE_PASSWORD,
	)

	return nil
}

type Node struct {
	Username  string
	Hostname  string
	Password  util.HiddenString `env:"-"`
	Socket    string
	Db        string
	TableName string `yaml:"table_name"`
	Type      string
	TLS       tls.Config
	AWS       aws.RDS
	MaxConn   uint           `yaml:"max_conn"`
	MaxIdle   uint           `yaml:"max_conn_idle"`
	Flags     ff.Subset      `yaml:"-"          json:"-" deep:"-"`
	MySQL     map[string]any // MySQL-specific options
	final     bool
}

func (c *Node) Finalize(tableName string, flags ff.Set) error {
	if c.final {
		return nil
	}

	util.SetEnvVars(c)
	util.SetEnvVars(&c.AWS)
	util.SetEnvVars(&c.TLS)

	if c.Hostname != "" && c.Socket != "" {
		return fmt.Errorf("hostname and socket are mutually exclusive (set one or the other)")
	}

	if c.AWS.IAMAuth == false && c.AWS.PasswordSecret == "" && c.Password == "" {
		return fmt.Errorf("no password source set")
	}

	// SQL table name defaults to DDB table name
	if c.TableName == "" {
		c.TableName = tableName
	}
	if c.TableName != "" && !ddb.ValidTableName(c.TableName) {
		return fmt.Errorf("invalid table_name: %s", c.TableName)
	}

	if c.Username == "" {
		c.Username = DEFAULT_USER
	}

	if !util.EnvVar.MatchString(string(c.Password)) && !util.FileExists(string(c.Password)) && !flags.Disabled(ff.SAFE_PASSWORD) {
		return fmt.Errorf("password literal not allowed unless safe-password disabled, must be ${ENV_VAR} or file")
	}

	if c.Db == "" {
		c.Db = DEFAULT_DB
	}
	if !ddb.ValidTableName(c.Db) {
		return fmt.Errorf("invalid db name: %s", c.Db)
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
		return fmt.Errorf("tls: %s", err)
	}

	if c.Type != "" {
		switch c.Type {
		case MYSQL, POSTGRES:
			// ok
		default:
			return fmt.Errorf("invalid database type: %s", c.Type)
		}
	} else {
		// Try to autodetect node type
		switch {
		case strings.HasSuffix(c.Hostname, `:3306`), strings.Contains(c.Socket, `mysql`):
			c.Type = MYSQL
		case strings.HasSuffix(c.Hostname, `:5432`), strings.Contains(c.Socket, `postgres`):
			c.Type = POSTGRES
		default:
			return fmt.Errorf("cannot autodetect database type (MySQL or Postgres)")
		}
	}

	c.Flags = flags.Using(
		ff.MYSQL_TLS,
		ff.AWS_RDS_TLS,
	)
	c.final = true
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
		} else if tlsCfg.ServerName == "" {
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
	// Save addr+username in case there are >1 users on the same host.
	Repo.Add(DSNKey(credentials.Username, addr), reloadCreds)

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

	passwdLiteral := string(cfg.Password)
	switch {
	case util.EnvVar.MatchString(passwdLiteral):
		return func(context.Context) (Credentials, error) {
			return Credentials{
				Password: util.HiddenString(os.Getenv(passwdLiteral[2 : len(passwdLiteral)-1])), // ${VAR} -> VAR
				Username: cfg.Username,
			}, nil
		}, nil
	case util.FileExists(passwdLiteral):
		return func(context.Context) (Credentials, error) {
			fi, err := os.Stat(passwdLiteral)
			if err != nil {
				return Credentials{}, err
			}
			if perm := fi.Mode().Perm(); perm != 0o600 && perm != 0o400 {
				return Credentials{}, fmt.Errorf("%s has permissions %04o, must be 0600 or 0400 (chmod 600)", passwdLiteral, perm)
			}
			bytes, err := os.ReadFile(passwdLiteral)
			if err != nil {
				return Credentials{}, err
			}
			return Credentials{
				// Trim trailing newline, e.g. from "echo passwd > file"
				Password: util.HiddenString(strings.TrimRight(string(bytes), "\r\n")),
				Username: cfg.Username,
			}, nil
		}, nil
	default: // password literal
		return func(context.Context) (Credentials, error) {
			return Credentials{
				Password: util.HiddenString(cfg.Password),
				Username: cfg.Username,
			}, nil
		}, nil
	}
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

func DSNKey(user, addr string) string { return user + "@" + addr }

type repo struct {
	m *sync.Map
}

var Repo = &repo{
	m: &sync.Map{},
}

func (r *repo) Add(dsnKey string, f CredentialFunc) error {
	r.m.Store(dsnKey, f)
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

	f, ok := r.m.Load(DSNKey(cfg.User, cfg.Addr))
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
