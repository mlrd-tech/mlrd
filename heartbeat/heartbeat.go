// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

// Package heartbeat provides an SQL table-backed fleet heartbeat store.
// mlrd heartbeats are primarily used during migration to ensure the fleet
// moves together during migration steps. Keeper is the primary interface.
package heartbeat

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/mlrd-tech/mlrd"
	"github.com/mlrd-tech/mlrd/db"
	"github.com/mlrd-tech/mlrd/ff"
	"github.com/mlrd-tech/mlrd/mlog"
	"github.com/mlrd-tech/mlrd/store"
	"github.com/mlrd-tech/mlrd/util"
)

type Config struct {
	Alive util.Duration //  1s
	Dead  util.Duration // >8s
	SQL   *db.Node
}

func (c *Config) Finalize(tableName string, flags ff.Set, sqlPrimary db.Node) error {
	if c.Alive.D == 0 {
		c.Alive.S = "1s"
		c.Alive.D = 1 * time.Second
	}
	if c.Dead.D == 0 {
		c.Dead.S = "8s"
		c.Dead.D = 8 * time.Second
	}

	if c.Alive.D >= c.Dead.D {
		return fmt.Errorf("heartbeat.alive frequency must be less than dead frequency")
	}
	if c.Dead.D <= c.Alive.D {
		return fmt.Errorf("heartbeat.dead frequency must be greater than alive frequency")
	}

	if c.SQL == nil {
		c.SQL = &sqlPrimary
	} else {
		if err := c.SQL.Finalize(tableName, flags); err != nil {
			return err
		}
	}
	return nil
}

type State struct {
	ConfigStep  byte // config.migration.step
	RunningStep byte // migration/Guide.Running()
	WaitingStep byte // migration/Guide.Waiting()
	ReadOnly    bool // api/table.readOnly (atomic)
}

var Wait func(d time.Duration) <-chan time.Time = newTicker

func newTicker(d time.Duration) <-chan time.Time {
	t := time.NewTicker(d)
	return t.C
}

type Keeper interface {
	Init(context.Context, func() State, func(bool)) error
	Start()
	Stop(context.Context) error
	Rank() (r int, n int)
	AllReady(ctx context.Context, step byte) error
	Table() string
}

type hb struct {
	tableName  string
	store      store.Heartbeat
	hbChan     chan struct{}
	alive      time.Duration
	dead       time.Duration
	state      func() State
	online     bool
	onlineFunc func(s bool)
	rank       int
	count      int
}

var _ Keeper = &hb{}

func NewKeeper(tableName string, cfg Config, store store.Heartbeat) *hb {
	return &hb{
		tableName: tableName,
		alive:     cfg.Alive.D,
		dead:      cfg.Dead.D,
		hbChan:    make(chan struct{}),
		store:     store,
		count:     1, // must be at least 1 shard
	}
}

func (k *hb) Table() string { return k.store.Table() }

func (k *hb) Init(ctx context.Context, stateFunc func() State, onlineFunc func(bool)) error {
	k.state = stateFunc
	k.onlineFunc = onlineFunc

	s := k.state()
	if err := k.store.Init(ctx, s.ConfigStep, s.ReadOnly); err != nil {
		return err
	}

	k.online = true
	k.onlineFunc(k.online)
	return nil
}

func (k *hb) Start() {
	go k.update()
	go k.reap()
}

func (k *hb) update() {
	// ~~ DO NOT recover on panic! If this breaks, mlrd needs to crash
	c := Wait(k.alive)
	n := 0
	for {
		select {
		case <-c:
			updated := false
			for range 2 {
				s := k.state()
				ctx, cancel := context.WithTimeout(context.Background(), 480*time.Millisecond)
				err := k.store.Update(ctx, s.RunningStep, s.WaitingStep, s.ReadOnly)
				cancel()
				if err != nil {
					mlog.Warn(mlog.MIGRATION, k.tableName, "heartbeat update: %s", err)
					continue
				}
				updated = true
				break
			}

			// Report online/offline status only when it changes
			if k.online != updated {
				k.onlineFunc(updated)
				k.online = updated
			}

			// Update rank every minute (if successful hb update, else no point
			// to query table again)
			if updated {
				if n%60 == 0 {
					ctx, cancel := context.WithTimeout(context.Background(), 800*time.Millisecond)
					all, err := k.store.All(ctx)
					cancel()
					if err != nil {
						mlog.Warn(mlog.MIGRATION, k.tableName, "heartbeat rank: %s", err)
						continue
					}
					sort.Sort(store.HeartbeatById(all))
					k.count = len(all)
					k.rank = 0
					for r := range all {
						if all[r].Id == mlrd.Id {
							k.rank = r
							break
						}
					}
				}
				n += 1
			}
		case <-k.hbChan:
			mlog.Info(mlog.MIGRATION, k.tableName, "heartbeat shutdown")
			return
		}
	}
}

func (k *hb) reap() {
	c := Wait(k.dead)
	for {
		select {
		case <-c:
			ctx, cancel := context.WithTimeout(context.Background(), k.dead/2)
			n, err := k.store.ReapDead(ctx, k.dead)
			cancel()
			if err != nil {
				mlog.Error(mlog.MIGRATION, k.tableName, "heartbeat update error: %s", err)
			}
			if n > 0 {
				mlog.Warn(mlog.MIGRATION, k.tableName, "reaped %d dead mlrd instances", n)
			}
		case <-k.hbChan:
			mlog.Info(mlog.MIGRATION, k.tableName, "heartbeat shutdown")
			return
		}
	}
}

func (k *hb) Stop(ctx context.Context) error {
	close(k.hbChan) // stop update and reap goroutines
	var err error
	for range 2 {
		if err = k.store.RemoveOne(ctx, mlrd.Id); err == nil {
			return nil
		}
		mlog.Warn(mlog.HEARTBEAT, k.tableName, "delete heartbeat: %v", err)
		time.Sleep(200 * time.Millisecond)
	}
	return err
}

func (k *hb) Rank() (int, int) {
	return k.rank, k.count
}

func (k *hb) AllReady(ctx context.Context, step byte) error {
	all, err := k.store.All(ctx)
	if err != nil {
		return err
	}
	for _, i := range all {
		// mlrd is ready if alive and (wait=fn or wait=0 and run=fn)
		dead := time.Since(i.LastHeartbeat) > k.dead
		ready := !dead && (i.WaitingStep == step || (i.WaitingStep == 0 && i.RunningStep == step))
		if !ready {
			// only takes 1 not ready mlrd to prove not all ready
			return fmt.Errorf("mlrd %s not ready: waiting %d, running %d", i.Id, i.WaitingStep, i.RunningStep)
		}
	}
	return nil
}
