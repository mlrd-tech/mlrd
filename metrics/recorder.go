// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package metrics

import (
	"fmt"
	"math"
	"math/rand"
	"slices"
	"sync"

	"github.com/mlrd-tech/mlrd/mlog"
)

type Recorder struct {
	report      Report
	*sync.Mutex      // guards bufPtr
	bufPtr      *buf // points to bufA or bufB
	reportMux   *sync.Mutex
	tableName   string
	bufA        buf
	bufB        buf
	pValues     []float64 // 99 -> 0.99
	pNames      []string  // percentile names
	disabled    bool
	sys         bool
}

type buf struct {
	co []int64
	ga []gauge
}

func NewRecorder(sys, disabled bool, cfg *Config, tableName string) *Recorder {
	var nco, nga int
	if sys {
		nco = SystemCounterCount
		nga = SystemGaugeCount
	} else {
		nco = TableCounterCount
		nga = TableGaugeCount
	}

	tm := &Recorder{
		tableName: tableName,
		Mutex:     &sync.Mutex{},
		bufA: buf{
			co: make([]int64, nco),
			ga: make([]gauge, nga),
		},
		bufB: buf{
			co: make([]int64, nco),
			ga: make([]gauge, nga),
		},
		sys:       sys,
		reportMux: &sync.Mutex{},
	}
	tm.bufPtr = &tm.bufA

	tm.disabled = disabled
	if tm.disabled {
		return tm
	}

	for i := range nga {
		tm.bufA.ga[i] = newGauge()
		tm.bufB.ga[i] = newGauge()
	}

	percentiles := cfg.Percentiles
	tm.pNames = make([]string, len(percentiles))   // 99.9 -> "p999"
	tm.pValues = make([]float64, len(percentiles)) // 99.9 -> 0.999
	for i, pf := range percentiles {
		if _, ff := math.Modf(pf); ff == 0 {
			tm.pNames[i] = fmt.Sprintf("p%d", int(pf))
		} else {
			tm.pNames[i] = fmt.Sprintf("p%d", int(pf*10.0))
		}
		tm.pValues[i] = pf / 100.0
	}

	tm.report = tm.NewReport()

	return tm
}

func (tm *Recorder) Inc(mn CounterType) {
	tm.Lock()
	tm.bufPtr.co[mn] += 1
	tm.Unlock()
}

func (tm *Recorder) Inc2(mn1, mn2 CounterType) {
	tm.Lock()
	tm.bufPtr.co[mn1] += 1
	tm.bufPtr.co[mn2] += 1
	tm.Unlock()
}

func (tm *Recorder) Inc3(mn1, mn2, mn3 CounterType) {
	tm.Lock()
	tm.bufPtr.co[mn1] += 1
	tm.bufPtr.co[mn2] += 1
	tm.bufPtr.co[mn3] += 1
	tm.Unlock()
}

func (tm *Recorder) IncSet(set ...CounterType) {
	tm.Lock()
	for _, mn := range set {
		tm.bufPtr.co[mn] += 1
	}
	tm.Unlock()
}

func (tm *Recorder) IncN(mn CounterType, n int) {
	tm.Lock()
	tm.bufPtr.co[mn] += int64(n)
	tm.Unlock()
}

func (tm *Recorder) Record(mn GaugeType, ms int64) {
	if tm.disabled {
		return
	}
	tm.Lock()
	tm.bufPtr.ga[mn].record(ms)
	tm.Unlock()
}

func (tm *Recorder) Adjust(mn GaugeType, n int64) {
	if tm.disabled {
		return
	}
	tm.Lock()
	curr := tm.bufPtr.ga[mn].last
	v := curr + n
	if v < 0 {
		names := TableGaugeNames
		if tm.sys {
			names = SystemGaugeNames
		}
		mlog.Error(mlog.METRICS, tm.tableName, "negative gauge: %s: cur %d, toggle %d", names[mn], curr, n)
		v = 0
	}
	tm.bufPtr.ga[mn].record(v)
	tm.Unlock()
}

// Get returns current values for the given counters in the same order.
// Currently, this is used only internally for testing to verify if certain
// operations happen (as indicated by related metrics have values > 0).
func (tm *Recorder) Get(counters ...CounterType) []int64 {
	v := make([]int64, len(counters))
	tm.Lock()
	for i, mn := range counters {
		v[i] = tm.bufPtr.co[mn]
	}
	tm.Unlock()
	return v
}

func (tm *Recorder) Report() Report {
	if tm.disabled {
		return Report{}
	}
	tm.reportMux.Lock()
	defer tm.reportMux.Unlock()

	// ----------------------------------------------------------------------
	// ~~
	// ~~ Swap buffer pointers under tm lock
	// ~~
	var report *buf // current recording
	tm.Lock()
	if tm.bufPtr == &tm.bufA {
		report = &tm.bufA    // report A
		tm.bufPtr = &tm.bufB // point to B
	} else {
		report = &tm.bufB    // report B
		tm.bufPtr = &tm.bufA // point to A
	}
	// Carry last value forward because metrics like Load depend on it
	for mn := range report.ga {
		tm.bufPtr.ga[mn].last = report.ga[mn].last
	}
	tm.Unlock()
	// ----------------------------------------------------------------------

	// report points to the _previous_ buffer that was receiving values.
	// Since reportMux is locked, the old values (i.e. previous buffer)
	// are guarded because only this func swaps the buffers (bufA/bufB).

	counterNames := TableCounterNames
	gaugeNames := TableGaugeNames
	if tm.sys {
		counterNames = SystemCounterNames
		gaugeNames = SystemGaugeNames
	}

	for n := range report.co {
		tm.report.Counters[counterNames[CounterType(n)]] += report.co[n] // save count
		report.co[n] = 0                                                 // reset count
	}

	for i := range report.ga {
		gn := gaugeNames[GaugeType(i)]

		tm.report.Gauges[gn+"_max"] = report.ga[i].max

		v := report.ga[i].values
		slices.Sort(v)

		n := float64(len(v))
		for i, pf := range tm.pValues {
			m := gn + "_" + tm.pNames[i] // foo_p99
			// nearest rank
			if n > 0 {
				x := int(math.Ceil(pf * n))
				tm.report.Gauges[m] = v[x-1]
			} else {
				tm.report.Gauges[m] = 0
			}
		}

		// Reset gauges except last (see comment above re "Carry...")
		report.ga[i].n = 0
		report.ga[i].max = 0
		report.ga[i].values = report.ga[i].values[:0]
		// ^ Reset values slice: len=0 but leave cap=N. This reuses the
		// underlying array, i.e. do not realloc
	}

	return tm.report
}

// Reset sets all counters and gauges to zero. This is used only for testing.
func (tm *Recorder) Reset() {
	tm.reportMux.Lock()
	defer tm.reportMux.Unlock()

	tm.Lock()
	defer tm.Unlock()
	report := tm.bufPtr

	for n := range report.co {
		report.co[n] = 0
	}

	for i := range report.ga {
		report.ga[i].n = 0
		report.ga[i].max = 0
		report.ga[i].last = 0
		report.ga[i].values = report.ga[i].values[:0]
	}
}

// Vitter's algorithm R: http://www.cs.umd.edu/~samir/498/vitter.pdf
var defaultSampleSize int64 = 2000

// gauge represents a single value.
type gauge struct {
	values []int64
	n      int64
	max    int64
	last   int64
}

func newGauge() gauge {
	return gauge{
		values: make([]int64, 0, defaultSampleSize),
	}
}

func (g *gauge) record(v int64) {
	if g.n < defaultSampleSize {
		g.values = append(g.values, v)
	} else {
		r := rand.Int63n(g.n)
		if r < defaultSampleSize {
			g.values[r] = v
		}
	}
	g.n++
	g.last = v
	if v > g.max {
		g.max = v
	}
}

// --------------------------------------------------------------------------

type Report struct {
	Counters map[string]int64 `json:"counters"`
	Gauges   map[string]int64 `json:"gauges"`
}

func (tm *Recorder) NewReport() Report {
	r := Report{
		Counters: map[string]int64{},
		Gauges:   map[string]int64{},
	}
	counterNames := TableCounterNames
	gaugeNames := TableGaugeNames
	if tm.sys {
		counterNames = SystemCounterNames
		gaugeNames = SystemGaugeNames
	}

	nco := len(tm.bufA.co)
	nga := len(tm.bufA.ga)

	for n := range nco {
		r.Counters[counterNames[CounterType(n)]] = 0
	}

	for n := range nga {
		gn := gaugeNames[GaugeType(n)]
		r.Gauges[gn+"_max"] = 0
		for i := range tm.pValues {
			m := gn + "_" + tm.pNames[i] // foo_p99
			r.Gauges[m] = 0
		}
	}

	return r
}
