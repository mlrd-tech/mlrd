// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package metrics_test

import (
	"testing"

	"github.com/go-test/deep"

	m "github.com/mlrd-tech/mlrd/metrics"
)

func Test_Names(t *testing.T) {
	//
	// System gauges
	//

	if m.SystemGaugeCount != len(m.SystemGaugeNames) {
		t.Errorf("gauge count %d != %d gauge names", m.SystemGaugeCount, len(m.SystemGaugeNames))
	}

	seen := map[string]byte{}
	for i := m.GaugeType(0); i < m.GaugeType(m.SystemGaugeCount); i++ {
		name := m.SystemGaugeNames[i]
		if name == "" {
			prev := m.SystemGaugeNames[i-1]
			t.Errorf("gauge %d has no name (after %s)", i, prev)
		} else {
			if f, ok := seen[name]; ok {
				t.Errorf("duplicate gauge name (#%d): %s, first used for metric #%d", i, name, f)
			} else {
				seen[name] = byte(i)
			}
		}
	}

	//
	// System counters
	//

	if m.SystemCounterCount != len(m.SystemCounterNames) {
		t.Errorf("wrong number of system counters vs. names: %d vs. %d", m.SystemCounterCount, len(m.SystemCounterNames))
	}

	seen = map[string]byte{}
	for i := m.CounterType(0); i < m.CounterType(m.SystemCounterCount); i++ {
		name := m.SystemCounterNames[i]
		if name == "" {
			prev := m.SystemCounterNames[i-1]
			t.Errorf("system counter %d has no name (after %s)", i, prev)
		} else {
			if f, ok := seen[name]; ok {
				t.Errorf("duplicate system counter name (#%d): %s, first used for metric #%d", i, name, f)
			} else {
				seen[name] = byte(i)
			}
		}
	}

	//
	// Table counters
	//

	if m.TableCounterCount != len(m.TableCounterNames) {
		t.Errorf("wrong number of table counters vs. names: %d vs. %d", m.TableCounterCount, len(m.TableCounterNames))
	}

	seen = map[string]byte{}
	for i := m.CounterType(0); i < m.CounterType(m.TableCounterCount); i++ {
		name := m.TableCounterNames[i]
		if name == "" {
			prev := m.TableCounterNames[i-1]
			t.Errorf("table counter %d has no name (after %s)", i, prev)
		} else {
			if f, ok := seen[name]; ok {
				t.Errorf("duplicate table counter name (#%d): %s, first used for metric #%d", i, name, f)
			} else {
				seen[name] = byte(i)
			}
		}
	}

	//
	// Table gauges
	//

	if m.TableGaugeCount != len(m.TableGaugeNames) {
		t.Errorf("gauge count %d != %d gauge names", m.TableGaugeCount, len(m.TableGaugeNames))
	}

	seen = map[string]byte{}
	for i := m.GaugeType(0); i < m.GaugeType(m.TableGaugeCount); i++ {
		name := m.TableGaugeNames[i]
		if name == "" {
			prev := m.TableGaugeNames[i-1]
			t.Errorf("gauge %d has no name (after %s)", i, prev)
		} else {
			if f, ok := seen[name]; ok {
				t.Errorf("duplicate gauge name (#%d): %s, first used for metric #%d", i, name, f)
			} else {
				seen[name] = byte(i)
			}
		}
	}
}

func init() {
	// Avoid false-positives like 95.19724333333333 != 95.1972
	deep.FloatPrecision = 4
}

var (
	// P90: https://www.itl.nist.gov/div898/handbook/prc/section2/prc262.htm
	control1    = []float64{95.1772, 95.1567, 95.1937, 95.1959, 95.1442, 95.0610, 95.1591, 95.1195, 95.1065, 95.0925, 95.1990, 95.1682}
	control1P90 = 95.1972
	control1Sum = 1141.7735
	control1Min = 95.0610
	control1Max = 95.1990
)

func TestTableMetrics(t *testing.T) {
	cfg := m.Default()
	tm := m.NewRecorder(false, false, &cfg, "foo")

	for i := int64(1); i <= 100; i++ {
		tm.Inc(m.ReqTable)
		tm.Record(m.TReqTableRead, i)
	}

	got := tm.Report()

	expect := tm.NewReport()
	expect.Counters["req_table"] = 100
	expect.Gauges["t_req_table_read_max"] = 100
	expect.Gauges["t_req_table_read_p99"] = 99
	expect.Gauges["t_req_table_read_p50"] = 50
	if diff := deep.Equal(got, expect); diff != nil {
		t.Error(diff)
	}

	for i := int64(1); i <= 100; i++ {
		tm.Inc(m.ReqTable)
		tm.Record(m.TReqTableRead, i)
	}

	got = tm.Report()

	expect.Counters["req_table"] = 200
	expect.Gauges["t_req_table_read_max"] = 100
	expect.Gauges["t_req_table_read_p99"] = 99
	expect.Gauges["t_req_table_read_p50"] = 50
	if diff := deep.Equal(got, expect); diff != nil {
		t.Error(diff)
	}
}

func TestTableMetricsDisabled(t *testing.T) {
	cfg := m.Default()
	tm := m.NewRecorder(false, true, &cfg, "foo")
	for i := int64(1); i <= 100; i++ {
		tm.Inc(m.ReqTable)
		tm.Inc2(m.ReqRead, m.ReqGetOne)
		tm.Record(m.TReqTableRead, i)
	}
	tm.Report()
}

func TestMetrics4k(t *testing.T) {
	cfg := m.Default()
	cfg.Percentiles = []float64{99, 99.9}
	tm := m.NewRecorder(false, false, &cfg, "foo")

	for i := int64(1); i <= 4000; i++ {
		tm.Inc(m.ReqRead)
		tm.Record(m.TReqTableRead, i)
	}

	got := tm.Report()

	// Because of random sample after 2k samples, the percentiles
	// aren't deterministic, but anything lower than 3900 is probably
	// not right
	if got.Gauges["t_req_table_read_p999"] < 3900 {
		t.Errorf("t_req_table_read_p999 = %d, expected >= 3900", got.Gauges["t_req_table_read_p999"])
	}
	if got.Gauges["t_req_table_read_p99"] < 3900 {
		t.Errorf("t_req_table_read_p99 = %d, expected >= 3900", got.Gauges["t_req_table_read_p99"])
	}

	if got.Gauges["t_req_table_read_max"] != 4000 {
		t.Errorf("t_req_table_read_max = %d, expected 4000", got.Gauges["t_req_table_read_max"])
	}

	if got.Counters["req_read"] != 4000 {
		t.Errorf("req_table = %d, expected 4000", got.Gauges["request"])
	}
}

func TestSysLoad(t *testing.T) {
	cfg := m.Default()
	cfg.Percentiles = []float64{99, 99.9}
	tm := m.NewRecorder(true, false, &cfg, "")

	name := m.SystemGaugeNames[m.Load] + "_max"

	r := tm.Report()
	n := r.Gauges[name]
	if n != 0 {
		t.Errorf("load = %d, expected 0 start", n)
	}

	tm.Adjust(m.Load, 1)
	r = tm.Report()
	n = r.Gauges[name]
	if n != 1 {
		t.Errorf("load = %d, expected 1", n)
	}

	tm.Adjust(m.Load, -1)
	r = tm.Report()
	n = r.Gauges[name]
	if n != 0 {
		t.Errorf("load = %d, expected 0 again", n)
	}
}
