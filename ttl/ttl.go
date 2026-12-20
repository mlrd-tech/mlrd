// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

// Package ttl provides classic DDB TTL deletes.
package ttl

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/mlrd-tech/mlrd/bg"
	"github.com/mlrd-tech/mlrd/db"
	"github.com/mlrd-tech/mlrd/ddb"
	merr "github.com/mlrd-tech/mlrd/errors"
	"github.com/mlrd-tech/mlrd/mlog"
	"github.com/mlrd-tech/mlrd/shard"
	"github.com/mlrd-tech/mlrd/util"
)

var DefaultFreq = 1 * time.Hour

type Spec struct {
	Attribute string
	Type      ddb.Code
	// Condition string
	// Names     map[string]string
	// Values    ddb.Item
	Freq     util.Duration
	Parallel byte
}

func (s *Spec) Finalize() error {
	attrib := strings.TrimSpace(s.Attribute)
	if attrib == "" {
		return nil
	}
	s.Attribute = attrib
	if s.Type == ddb.ZERO {
		s.Type = ddb.N
	}
	if s.Freq.D == 0 {
		s.Freq = util.Duration{D: DefaultFreq}
	} else if s.Freq.D < time.Second {
		return fmt.Errorf("spec freq %s less than minimum: 1s", s.Freq.S)
	}
	return nil
}

type TTL struct {
	tbl      db.Table
	readOnly *atomic.Bool
	purpose  string
	shards   shard.Leaser
	pq       db.PurgeQuery
	freq     time.Duration
}

func NewTTL(tbl db.Table, readOnly *atomic.Bool, spec Spec, shards shard.Leaser, pri *ddb.Index, write func(context.Context, *ddb.WriteItem) merr.Error) *TTL {
	return &TTL{
		tbl:      tbl,
		readOnly: readOnly,
		purpose:  fmt.Sprintf(`ttl-%s`, spec.Attribute),
		shards:   shards,
		freq:     spec.Freq.D,
		pq: db.PurgeQuery{
			Column:     db.KeyColumn{Name: spec.Attribute, Code: ddb.N},
			Where:      db.Ident(spec.Attribute) + ` < UNIX_TIMESTAMP()`,
			Write:      write,
			PrimaryKey: pri,
		},
	}
}

var _ bg.Job = &TTL{}

func (ttl *TTL) Id() (string, string, mlog.Subsys) { return ttl.tbl.DDB, ttl.purpose, mlog.TTL }

func (ttl *TTL) Freq() time.Duration { return ttl.freq }

func (ttl *TTL) Run(bgctx context.Context) {
	if ttl.readOnly.Load() {
		mlog.Warn(mlog.TTL, ttl.tbl.DDB, "table read-only, TTL run skipped")
		return
	}

	// Limit a TTL delete run to 4 min. so in case it causes problems it's
	// limited to the monthly downtime allowed by four 9s. It could cause a
	// problem because it happens on writer and replicates, and extra write
	// load can tip over and already overloaded server. Granted, it shouldn't
	// cause a problem, but TTL deletes a very low priority, so don't risk it.
	timeout := min(ttl.freq/2, 4*time.Minute)
	ctx, cancel := context.WithTimeout(bgctx, timeout)
	defer cancel()

	// Get a shard that hasn't been worked on since the configured TTL freq.
	// If COUNT(mlrd) much > COUNT(shards), it's possible shard = nil because
	// the mlrd fleet already worked on all shards.
	sl, err := ttl.shards.Lease(ctx, ttl.purpose, ttl.freq)
	if err != nil {
		if err == shard.ErrNoShardsReady {
			mlog.Warn(mlog.TTL, ttl.tbl.DDB, "no shards ready to work")
			return // no shards need work
		}
		mlog.Warn(mlog.TTL, ttl.tbl.DDB, "shards.Lease: %s", err)
		return
	}
	defer func() { ttl.shards.Done(sl) }()

	// Connect directly to shard
	conn, err := sl.Shard.Conn(ctx)
	if err != nil {
		mlog.Warn(mlog.TTL, ttl.tbl.DDB, "Shard.Conn: %s", err)
		return
	}
	defer conn.Close()

	// Purge rows directly on shard
	err = db.Purge(ctx, ttl.tbl, conn, ttl.pq)
	if err != nil {
		mlog.Warn(mlog.TTL, ttl.tbl.DDB, "db.Purge: %s", err)
		return
	}
	sl.OK = true // work complete on this shard, don't re-lease until duration passes
}
