// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package test

import (
	"context"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"github.com/mlrd-tech/dt"
)

type Writer struct {
	h  *Harness
	ds Dataset
	// --
	*sync.Mutex // guards n
	n           int
	writing     *atomic.Bool
	wasWriting  bool
	nLast       int // last n after write lock acquired (old step)
	nFirst      int // first n after write re-enabled (new step)
	readOnly    int
	// --
	Done chan struct{}
}

func NewWriter(h *Harness, ds Dataset) *Writer {
	return &Writer{
		h:       h,
		ds:      ds,
		writing: &atomic.Bool{},
		Done:    make(chan struct{}),
		Mutex:   &sync.Mutex{},
	}
}

func (w *Writer) Run(ctx context.Context) {
	defer func() {
		close(w.Done)
		log.Printf("Writer done: last=%d | first=%d | was writing=%t  n=%d, ro=%d ", w.nLast, w.nFirst, w.wasWriting, w.n, w.readOnly)
	}()
	w.n = 0
	var err error
	wasReadOnly := false
	f := func(werr error) { err = werr }
	for ctx.Err() == nil {
		w.h.ErrorHandler(f)
		w.writing.Store(true)
		w.h.UpdateItem(
			w.ds.TableName,
			w.ds.Rows[0],
			"SET w = :n",
			nil,
			dt.M(":n", dt.N(w.n+1)),
			WithCondition("attribute_exists(Artist)"),
		)
		w.writing.Store(false)
		if err != nil {
			wasReadOnly = true
			w.readOnly += 1
		} else {
			w.Lock()
			w.n += 1 // written
			if wasReadOnly {
				wasReadOnly = false
				w.nFirst = w.n
			}
			w.Unlock()
		}
		time.Sleep(1 * time.Millisecond)
	}
}

func (w *Writer) WriteLock() {
	w.wasWriting = w.writing.Load()
	w.Lock()
	w.nLast = w.n
	w.Unlock()
}
