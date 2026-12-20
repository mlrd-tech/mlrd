// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package shard

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/mlrd-tech/mlrd"
	"github.com/mlrd-tech/mlrd/db"
	"github.com/mlrd-tech/mlrd/mlog"
)

// StoreBackedLeaser uses an SQL store to store leases and serialize access
// with other mlrd instances. It allows mlrd to lease multiple shards at once
// for the same purpose, up to the maximum number of shards, but background
// specific work limits this by default (e.g. ttl.[].parallel=0|1).
type StoreBackedLeaser struct {
	tableName string
	store     db.ShardLeaseStore
	inv       Inventory
	s         *sync.RWMutex
	shards    map[string]Shard // Shard.Id => db.Shard
	j         *sync.RWMutex
	jobs      map[string][]string // purpose => shard IDs
	l         *sync.RWMutex
	leases    map[string][]*leaseRow // purpose => active leases
	// --
	refreshChan   chan struct{}
	stopChan      chan struct{}
	RefreshedChan chan struct{} // for testing
}

var _ Leaser = &StoreBackedLeaser{}

type leaseRow struct {
	row db.ShardLeaseRow
	rec Lease
}

func NewLeaser(ctx context.Context, shards Inventory, store db.ShardLeaseStore, tbl db.Table) *StoreBackedLeaser {
	m := &StoreBackedLeaser{
		tableName:     tbl.DDB,
		inv:           shards,
		store:         store,
		s:             &sync.RWMutex{},
		j:             &sync.RWMutex{},
		l:             &sync.RWMutex{},
		jobs:          map[string][]string{},
		leases:        map[string][]*leaseRow{},
		refreshChan:   make(chan struct{}, 1),
		RefreshedChan: make(chan struct{}, 1),
		stopChan:      make(chan struct{}),
	}
	go m.refreshInventory()
	go m.releaseExpired()
	return m
}

func (m *StoreBackedLeaser) Stop(ctx context.Context) error {
	close(m.stopChan)
	return nil
}

// Refresh makes the leaser update its internal list of shards from its
// Inventory. The leaser updates automatically, but if shards change
// different mlrd instances can be come out of sync.
func (m *StoreBackedLeaser) Refresh(ctx context.Context) error {
	select {
	case m.refreshChan <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	return nil
}

func (m *StoreBackedLeaser) Table() (string, string) { return m.store.Table() }

func (m *StoreBackedLeaser) refreshInventory() {
	var wait time.Duration
	for {
		ctx, cancel := context.WithTimeout(mlrd.Ctx, 10*time.Second)
		shards, err := m.inv.Shards()
		if err != nil {
			mlog.Warn(mlog.SHARDING, m.tableName, "inventory: %s", err)
			wait = 20 * time.Second
		} else {
			wait = 1 * time.Hour // @todo configurable

			// Build new shard ID => shard map and a list of newly added shards
			m.s.RLock()
			shardsById := map[string]Shard{}
			newShardIds := []string{}
			for i := range shards {
				id := shards[i].Id()
				shardsById[id] = shards[i]
				if _, ok := m.shards[id]; !ok {
					newShardIds = append(newShardIds, id)
				}
			}

			// Build list of removed shards but...
			removedShards := map[string]bool{}
			for _, have := range m.shards {
				if _, ok := shardsById[have.Id()]; !ok {
					removedShards[have.Id()] = true
				}
			}
			m.s.RUnlock()

			// If removed by locally active, add back into shards (i.e. keep
			// it) so it's seen as removed on next refresh and, presuming job
			// is done by then, removed from the store. Other mlrd might try
			// to remove it, but they'll fail because shard is claimed by this
			// job.
			m.l.RLock()
			for shardId := range removedShards {
				active := false
				for purpose := range m.leases {
					for _, a := range m.leases[purpose] {
						if a != nil && a.row.Shard == shardId {
							mlog.Warn(mlog.SHARDING, m.tableName, "shard %s removed but job %s still active", shardId, a.row.Purpose)
							active = true
							break
						}
					}
				}
				if active {
					shardsById[shardId] = m.shards[shardId]
					delete(removedShards, shardId)
				}
			}
			m.l.RUnlock()

			// Swap in new, current shard map first so by the time any mlrd
			// has added the shards to the store Lease can see it in this map.
			m.s.Lock()
			m.shards = shardsById
			m.s.Unlock()

			// Remove removed shards from store if they're not still claimed
			for shardId := range removedShards {
				if err = m.store.Remove(ctx, shardId); err != nil {
					mlog.Warn(mlog.SHARDING, m.tableName, "remove shard: %s: %v", shardId, err)
				}
			}

			// All all new shards to all known jobs. This races with other mlrd
			// but store is designed to handle this. This makes the new shards
			// available to lease to jobs.
			m.j.RLock()
			if len(newShardIds) > 0 {
				for purpose := range m.jobs {
					if err = m.store.Add(ctx, purpose, newShardIds); err != nil {
						mlog.Warn(mlog.SHARDING, m.tableName, "add new shards: %s: %v", purpose, err)
					}
				}
			}
			m.j.RUnlock()

			// If called by Refresh, signal it's done
			select {
			case m.RefreshedChan <- struct{}{}:
			default:
			}
		}
		cancel()

		select {
		case <-time.After(wait):
		case <-m.refreshChan:
		case <-m.stopChan:
			return
		case <-mlrd.Ctx.Done():
			return
		}
	}
}

// Lease returns the next ShardLease for a given purpose that hasn't been
// successfully worked since the given duration. The duration prevents
// overworking a shard. For example, if 20 mlrd are deployed but the table
// isn't sharded, all 20 try to work the single table (MonoShard), which is
// overkill. The common duration use case is ttl.Spec.Freq: a shard
// needs to be checked only once per frequency. On a MonoShard, this
// means 1/20 mlrd obtains the lease per frequency; the rest do nothing.
func (m *StoreBackedLeaser) Lease(ctx context.Context, purpose string, d time.Duration) (sl Lease, err error) {
	m.s.RLock() // read only shards
	defer m.s.RUnlock()
	m.j.Lock() // might modify jobs
	defer m.j.Unlock()
	m.l.Lock() // will modify leases
	defer m.l.Unlock()

	// Make sure first shard inventory has run
	nShards := len(m.shards)
	if nShards == 0 {
		err = fmt.Errorf("shard inventory not loaded yet")
		return
	}

	// On first time seeing this purpose, create new free leases for every
	// <purpose, shard> pair. This races with other mlrd but the store handles
	// that (i.e. duplicate key errors).
	if _, ok := m.jobs[purpose]; !ok {
		mlog.Info(mlog.SHARDING, m.tableName, "creating %s leases", purpose)
		shardIds := slices.Collect(maps.Keys(m.shards))
		if err = m.store.Add(ctx, purpose, shardIds); err != nil {
			return
		}
		m.jobs[purpose] = shardIds
	}

	// Find next free slot in lease list for this purpose. This is usually a
	// previously freed slot (nil),
	free := -1
	ll, ok := m.leases[purpose]
	if !ok {
		ll = []*leaseRow{nil}
		m.leases[purpose] = ll
	}
	for i, a := range ll {
		if a == nil {
			free = i
			break
		}
	}
	if free == -1 {
		if len(ll) < nShards {
			ll = append(ll, nil)
			free = len(ll) - 1
			m.leases[purpose] = ll
		} else {
			err = ErrNoMoreLeases
			return
		}
	}

	// Try to obtain a lease from the low-level lease store. If no error but
	// Id=0, then no shards were ready to be worked again for this purpose.
	var r db.ShardLeaseRow
	r, err = m.store.Claim(ctx, purpose, d)
	if err != nil {
		return
	}
	if r.Id == 0 {
		err = ErrNoShardsReady
		return
	}

	// Lease store returns the shard ID which should be in the shard map unless
	// it was just added by another mlrd but this one hasn't refreshed, so try
	// a refresh before return an error.
	shard, ok := m.shards[r.Shard]
	if !ok {
		time.Sleep(700 * time.Millisecond)
		m.Refresh(ctx)
		shard, ok = m.shards[r.Shard]
		if !ok {
			mlog.Error(mlog.SHARDING, m.tableName, "cannot find shard %s in inventory after forced refresh", r.Shard)
			ctx, cancel := context.WithTimeout(context.Background(), 9*time.Second)
			defer cancel()
			if err := m.store.Release(ctx, r, false); err != nil {
				mlog.Warn(mlog.BG, m.tableName, "error releasing lease: %s", err)
			}
			err = ErrNoShardsReady
			return
		}
	}

	sl = Lease{
		Shard:   shard,
		Purpose: purpose,
		Created: time.Now(),
		Expires: time.Now().Add(d),
		LeaseNo: free,
	}
	m.leases[purpose][free] = &leaseRow{
		row: r,
		rec: sl,
	}
	return sl, nil
}

// Done releases the shard lease; it must be called after Lease. If OK is
// true, the work completed and the shard is marked "worked" so it's not
// re-leased until the Lease duration passes; else, it's "worked" timestamp
// isn't updated so it can be re-leased and retried sooner.
func (m *StoreBackedLeaser) Done(sl Lease) {
	m.l.Lock()
	defer m.l.Unlock()
	ll, ok := m.leases[sl.Purpose]
	if !ok {
		mlog.Warn(mlog.BG, m.tableName, "no shard lease for %+v", sl)
		return
	}
	if sl.LeaseNo > len(ll)-1 {
		mlog.Error(mlog.BG, m.tableName, "invalid lease numbers: %d > %d", sl.LeaseNo, len(ll)-1)
		return
	}
	a := ll[sl.LeaseNo]
	if a == nil {
		mlog.Error(mlog.BG, m.tableName, "nil lease: %+v", sl)
		return
	}
	if a.rec.LeaseNo != sl.LeaseNo {
		mlog.Error(mlog.BG, m.tableName, "lease mismatch: %+v != %+v (%+v)", sl, a.rec, a.row)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := m.store.Release(ctx, ll[sl.LeaseNo].row, sl.OK); err != nil {
		mlog.Warn(mlog.BG, m.tableName, "error releasing lease: %s", err)
	}
	ll[sl.LeaseNo] = nil // free slot
}

func (m *StoreBackedLeaser) releaseExpired() {
	ticker := time.NewTicker(1 * time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
		case <-m.stopChan:
			return
		case <-mlrd.Ctx.Done():
			return
		}

		ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
		all, err := m.store.All(ctx)
		if err != nil {
			cancel()
			mlog.Error(mlog.SHARDING, m.tableName, "store.All: %v", err)
		}
		now := time.Now()
		for _, le := range all {
			if le.Expires.After(now) {
				continue
			}
			mlog.Error(mlog.SHARDING, m.tableName, "lease expired, releasing: %+v", le)
			if err := m.store.Release(ctx, le, false); err != nil {
				mlog.Warn(mlog.BG, m.tableName, "error releasing lease: %s", err)
			}
		}
		cancel()
	}
}

// --------------------------------------------------------------------------
// Methods for testing

func (m *StoreBackedLeaser) Active() [][]string {
	m.l.RLock()
	defer m.l.RUnlock()
	active := [][]string{}
	for purpose := range m.leases {
		for _, l := range m.leases[purpose] {
			if l == nil {
				continue
			}
			active = append(active, []string{purpose, l.rec.Shard.Id()})
		}
	}
	return active
}

func (m *StoreBackedLeaser) Store() db.ShardLeaseStore { return m.store }
