// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package bg_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mlrd-tech/mlrd/bg"
	"github.com/mlrd-tech/mlrd/mlog"
	"github.com/mlrd-tech/mlrd/test"
)

func TestBg(t *testing.T) {
	jr := bg.NewJobRunner()

	runs := &atomic.Uint32{}
	runReturn := make(chan struct{}, 1)
	run := func(bgctx context.Context) {
		runs.Add(1)
		<-runReturn
	}

	tableName := "t1"
	purpose := "test1"
	job1 := test.MockJob{
		IdFunc:   func() (string, string, mlog.Subsys) { return tableName, purpose, mlog.TTL },
		FreqFunc: func() time.Duration { return 320 * time.Millisecond },
		RunFunc:  run,
	}

	r, err := jr.Save(job1)
	test.Nil(t, err)
	if r == nil {
		t.Fatal("Save returned nil *SavedJob, expected a value")
	}

	_, err = jr.Save(job1)
	if err == nil {
		t.Errorf("no error saving same job, expected error")
	}

	r.RunChan = make(chan struct{}, 1)

	for range 2 {
		runReturn <- struct{}{} // let Run return when it's called
		err = jr.Run(job1)
		test.Nil(t, err)

		// Running an already running job should return an error
		err = jr.Run(job1)
		if err == nil {
			t.Error("no error on double Run, expected an error")
		}

		time.Sleep(job1.FreqFunc())
		time.Sleep(20 * time.Millisecond)

		if jr.Running(job1) != true {
			t.Error("Running = false, expected true after Run")
		}

		err = jr.Stop(t.Context(), job1, false)
		test.Nil(t, err)

		if jr.Running(job1) != false {
			t.Error("Running = true, expected false after Stop")
		}

		runCount := runs.Load()
		if runCount != 1 {
			t.Errorf("got runs = %d, expected 1", runCount)
		}

		// Should be able to run same job again (i.e. restart it)
		runs.Store(0)
	}

	err = jr.Shutdown(t.Context())
	test.Nil(t, err)

	err = jr.Run(job1)
	if err == nil {
		t.Errorf("no error on Run after Shutdown, expected error")
	}
}

// Stop must wait for a running job to return, not just cancel its context.
func TestStopRunningJob(t *testing.T) {
	started := make(chan struct{})
	returned := make(chan struct{})
	job := test.MockJob{
		IdFunc:   func() (string, string, mlog.Subsys) { return "t1", "test1", mlog.TTL },
		FreqFunc: func() time.Duration { return time.Hour },
		RunFunc: func(ctx context.Context) {
			close(started)
			<-ctx.Done()
			time.Sleep(100 * time.Millisecond) // still running after ctx canceled
			close(returned)
		},
	}

	jr := bg.NewJobRunner()
	r, err := jr.Save(job)
	test.Nil(t, err)
	tick := make(chan time.Time, 1)
	r.WaitChan = tick // run job on demand, not on Freq
	test.Nil(t, jr.Run(job))

	tick <- time.Now()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for job to run")
	}

	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	test.Nil(t, jr.Stop(ctx, job, true))

	select {
	case <-returned:
	default:
		t.Error("Stop returned before running job returned")
	}
	if jr.Running(job) {
		t.Error("Running = true, expected false after Stop")
	}
}
