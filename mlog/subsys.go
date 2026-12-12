// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package mlog

type Subsys byte

const (
	NONE    Subsys = iota
	INIT           // config, one-time init (all subsys)
	API            // HTTP server, endpoint handlers, restart
	TABLE          // requests
	DDB            // ddb client, aws
	SQL            // sql store: connection, queries
	EXPR           // expr parsing (everywhere: lexer, ddb, sql)
	METRICS        // metric recorder and reporter
	MIGRATION
	HEARTBEAT
	TTL
	BG
	SHARDING
	TEST
	// --
	subsysCount
)

func (s Subsys) String() string {
	switch s {
	case INIT:
		return "init"
	case API:
		return "api"
	case TABLE:
		return "table"
	case DDB:
		return "ddb"
	case SQL:
		return "sql"
	case EXPR:
		return "expr"
	case METRICS:
		return "metrics"
	case MIGRATION:
		return "migration"
	case HEARTBEAT:
		return "heartbeat"
	case TTL:
		return "ttl"
	case BG:
		return "bg"
	case SHARDING:
		return "sharding"
	case TEST:
		return "test"
	case NONE:
		return ""
	}
	panic("invalid subsys")
}

// Name to number used by log
var num = map[string]Subsys{
	"api":       API,
	"ddb":       DDB,
	"expr":      EXPR,
	"heartbeat": HEARTBEAT,
	"init":      INIT,
	"metrics":   METRICS,
	"migration": MIGRATION,
	"sql":       SQL,
	"table":     TABLE,
	"ttl":       TTL,
	"bg":        BG,
	"sharding":  SHARDING,
	"test":      TEST,
	"":          NONE,
}

func Number(s string) Subsys {
	return num[s]
}
