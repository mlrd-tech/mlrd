// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

// Package bg provides a framework for running background jobs. TTL deletes are
// the main use case.
package bg

import (
	"context"
	"fmt"
	"runtime/debug"
	"sync"
	"time"

	"github.com/mlrd-tech/mlrd/mlog"
)

// Job is anything that needs to run at a certain frequency. For example,
// ttl.TTL implements Job because it runs periodically in the background.
type Job interface {
	Id() (tableName, purpose string, s mlog.Subsys)
	Freq() time.Duration
	Run(context.Context)
}

// JobRunner stores and runs jobs. Each job runs at its own Job.Freq. The API
// creates and runs a JobRunner per-table.
type JobRunner struct {
	*sync.Mutex
	jobs map[string]*Runnable
}

// Runnable is a Job that's saved and runnable, possibly already running.
type Runnable struct {
	Job      Job
	WaitChan <-chan time.Time
	RunChan  chan struct{}
	StopChan chan struct{}
	DoneChan chan struct{}
	ctx      context.Context
	cancel   context.CancelFunc
}

func (r *Runnable) waitLoop() {
	defer close(r.DoneChan)
	tableName, purpose, subsys := r.Job.Id()
	mlog.Info(subsys, tableName, "background %s started", purpose)
	for {
		select {
		case <-r.WaitChan:
			doneChan := make(chan struct{})
			go func() { // running job
				defer func() {
					close(doneChan)
					if err := recover(); err != nil {
						mlog.Error(subsys, tableName, "PANIC: %s: %v: %s", purpose, err, debug.Stack())
					}
				}()
				r.Job.Run(r.ctx)
			}()

			// Wait for background job to complete or Stop/Shutdown
			select {
			case <-doneChan:
				// job done
			case <-r.StopChan:
				// Stop/stop called while job running. It'll cancel r.ctx to
				// make this running job stop.
				r.cancel()
				select {
				case <-doneChan:
					// running job done
				case <-time.After(20 * time.Second):
					mlog.Warn(subsys, tableName, "timeout waiting for background %s to stop ", purpose)
				}
				return
			}
		case <-r.StopChan:
			return
		}

		// Background job finished run
		select {
		case r.RunChan <- struct{}{}:
		default:
		}
	}
}

func NewJobRunner() *JobRunner {
	return &JobRunner{
		Mutex: &sync.Mutex{},
		jobs:  map[string]*Runnable{},
	}
}

func (bg *JobRunner) Save(j Job) (*Runnable, error) {
	bg.Lock()
	defer bg.Unlock()
	_, purpose, _ := j.Id()
	if _, ok := bg.jobs[purpose]; ok {
		return nil, fmt.Errorf("%s job already saved", purpose)
	}
	r := &Runnable{
		Job:      j,
		WaitChan: time.NewTicker(j.Freq()).C, // tests overwrite
	}
	bg.jobs[purpose] = r
	return r, nil
}

func (bg *JobRunner) Run(j Job) error {
	bg.Lock()
	defer bg.Unlock()
	_, purpose, _ := j.Id()
	r, ok := bg.jobs[purpose]
	if !ok {
		return fmt.Errorf("%s job not saved", purpose)
	}
	if r.StopChan != nil {
		return fmt.Errorf("%s job already running", purpose)
	}
	r.DoneChan = make(chan struct{})
	r.StopChan = make(chan struct{})
	r.ctx, r.cancel = context.WithCancel(context.Background())
	bg.jobs[purpose] = r
	go r.waitLoop()
	return nil
}

func (bg *JobRunner) Running(j Job) bool {
	bg.Lock()
	defer bg.Unlock()
	_, purpose, _ := j.Id()
	r, ok := bg.jobs[purpose]
	return ok && r.StopChan != nil
}

// Stop stops a background job. It is not idempotent on error.
func (bg *JobRunner) Stop(ctx context.Context, j Job, remove bool) error {
	bg.Lock()
	defer bg.Unlock()
	_, purpose, _ := j.Id()
	r, ok := bg.jobs[purpose]
	if !ok {
		return fmt.Errorf("%s job not saved", purpose)
	}
	return bg.stop(ctx, purpose, r, remove)
}

// Shutdown stops all background jobs. It's not idempotent on error.
func (bg *JobRunner) Shutdown(ctx context.Context) error {
	bg.Lock()
	defer bg.Unlock()
	errCnt := 0
	for p, r := range bg.jobs {
		// true = remove: shouldn't be needed on shutdown but remove just in
		// case other code tries to auto-restart a stopped job, make Run return
		// an error
		if err := bg.stop(ctx, p, r, true); err != nil {
			tableName, purpose, subsys := r.Job.Id()
			mlog.Warn(subsys, tableName, "JobRunner.Shutdown: background %s: %s", purpose, err)
			errCnt += 1
		}
	}
	if errCnt > 0 {
		return fmt.Errorf("%d jobs did not stop", errCnt)
	}
	return nil
}

func (bg *JobRunner) stop(ctx context.Context, purpose string, r *Runnable, remove bool) error {
	if r.StopChan != nil {
		close(r.StopChan) // stop waitLoop
		select {
		case <-r.DoneChan: // await waitLoop return
		case <-ctx.Done():
			return fmt.Errorf("stop timeout")
		}
		r.DoneChan = nil
		r.StopChan = nil
		tableName, purpose, subsys := r.Job.Id()
		mlog.Info(subsys, tableName, "background %s stopped", purpose)
	}
	if remove {
		delete(bg.jobs, purpose)
	}
	return nil
}
