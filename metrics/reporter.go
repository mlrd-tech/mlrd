// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package metrics

import (
	"context"
	"fmt"
	"time"

	"github.com/mlrd-tech/mlrd/mlog"
)

type Reporter struct {
	R         *Recorder
	TableName string
	Freq      time.Duration
	stopChan  chan struct{}
	oc        *OtelClient
}

func (r *Reporter) Start(ctx context.Context) error {
	if r.Freq < time.Second {
		panic("invalid Freq")
	}
	if r.R == nil {
		panic("invalid Recorder")
	}
	if !r.R.sys && r.TableName == "" {
		panic("invalid TableName")
	}
	oc, err := NewOtelClient(r.TableName)
	if err != nil {
		return err
	}
	r.oc = oc
	r.stopChan = make(chan struct{})
	go func() {
		for {
			doneChan := make(chan error, 1)
			go r.report(ctx, doneChan)
			err = <-doneChan
			if err == nil {
				mlog.Debug(mlog.METRICS, r.TableName, "metric.Reporter stopped")
				return
			}
			mlog.Error(mlog.METRICS, r.TableName, "metrics reporter crashed, restarting : %s", err)
			time.Sleep(time.Second)
		}
	}()
	return nil
}

func (r *Reporter) Stop(ctx context.Context) error {
	close(r.stopChan)
	return r.oc.exp.Shutdown(ctx)
}

func (r *Reporter) report(ctx context.Context, doneChan chan error) {
	defer func() {
		if err := recover(); err != nil {
			doneChan <- fmt.Errorf("PANIC: %v", err)
		} else {
			doneChan <- nil
		}
		close(doneChan)
	}()
	t := time.NewTicker(r.Freq)
	defer t.Stop()
	for {
		select {
		case <-t.C:
		case <-r.stopChan:
			return
		}
		t0 := time.Now()
		if err := r.oc.Send(ctx, r.R.Report()); err != nil {
			if ctx.Err() != nil {
				return
			}
			mlog.Warn(mlog.METRICS, r.TableName, "%s", err)
			r.R.Inc2(ErrMetrics, ErrTable)
		}
		if d := time.Since(t0); d > r.Freq {
			mlog.Warn(mlog.METRICS, r.TableName, "sending metrics took too long: %s > %s configured frequency", d, r.Freq)
		}
	}
}
