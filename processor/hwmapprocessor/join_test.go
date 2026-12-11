// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package hwmapprocessor

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const unjoined = "otelcol_hwmap_unjoined_points"

func supplyJoin() Join {
	return Join{
		Name:      "supply-fill",
		First:     JoinInput{Metric: "printer.supply.level", Index: "supply.index"},
		Second:    JoinInput{Metric: "printer.supply.capacity", Index: "supply.index"},
		Operation: "ratio",
		Target:    "printer.supply.fill",
		Unknown:   []float64{-1, -2, -3},
	}
}

func qnapJoin() Join {
	return Join{
		Name:      "qnap-usage",
		First:     JoinInput{Metric: "qnap.volume.size", Index: "volume.index"},
		Second:    JoinInput{Metric: "qnap.volume.free", Index: "volume.index"},
		Operation: "difference",
		Target:    "hw.logical_disk.usage",
	}
}

func supplyData(level, capacity int64) []spec {
	return []spec{
		gaugeOf("printer.supply.level", "1", ip(level, "supply.index", "1", "supply.color", "black")),
		gaugeOf("printer.supply.capacity", "1", ip(capacity, "supply.index", "1", "supply.color", "black", "extra", "x")),
	}
}

// Level 50 over capacity 200 gives 0.25 with the attributes of the level point.
func TestJoin_RatioKeepsFirstInputAttributes(t *testing.T) {
	h := newHarness(t, &Config{Joins: []Join{supplyJoin()}})

	got := h.run(build(nil, supplyData(50, 200)...))

	require.Len(t, got, 1)
	assert.Equal(t, "printer.supply.fill", got[0].metric)
	assert.Equal(t, "1", got[0].unit)
	assert.Equal(t, 0.25, got[0].value)
	assert.Equal(t, map[string]string{"supply.index": "1", "supply.color": "black"}, got[0].attrs)
}

// Each index pairs with its own partner, whatever the order of the points.
func TestJoin_PairsByIndex(t *testing.T) {
	h := newHarness(t, &Config{Joins: []Join{supplyJoin()}})
	md := build(nil,
		gaugeOf("printer.supply.level", "1", ip(10, "supply.index", "1"), ip(30, "supply.index", "2")),
		gaugeOf("printer.supply.capacity", "1", ip(100, "supply.index", "2"), ip(20, "supply.index", "1")),
	)

	got := h.run(md)

	require.Len(t, got, 2)
	assert.Equal(t, 0.5, got[0].value)
	assert.Equal(t, "1", got[0].attrs["supply.index"])
	assert.Equal(t, 0.3, got[1].value)
}

// -1, -2 and -3 in either input give no point.
func TestJoin_SentinelsGiveNoPoint(t *testing.T) {
	for _, s := range []int64{-1, -2, -3} {
		for name, data := range map[string][]spec{"level": supplyData(s, 200), "capacity": supplyData(50, s)} {
			h := newHarness(t, &Config{Joins: []Join{supplyJoin()}})

			got := h.run(build(nil, data...))

			assert.Empty(t, got, "%s %d", name, s)
			assert.Zero(t, h.counter(unjoined, "", ""), "%s %d is unknown, not unpaired", name, s)
		}
	}
}

// A point with no partner gives no output and is counted with its metric name.
func TestJoin_UnpairedPointIsCounted(t *testing.T) {
	h := newHarness(t, &Config{Joins: []Join{supplyJoin()}})
	md := build(nil,
		gaugeOf("printer.supply.level", "1", ip(50, "supply.index", "1"), ip(40, "supply.index", "2")),
		gaugeOf("printer.supply.capacity", "1", ip(200, "supply.index", "1"), ip(90, "supply.index", "7")),
	)

	got := h.run(md)

	require.Len(t, got, 1)
	assert.Equal(t, 0.25, got[0].value)
	assert.EqualValues(t, 1, h.counter(unjoined, "metric", "printer.supply.level"))
	assert.EqualValues(t, 1, h.counter(unjoined, "metric", "printer.supply.capacity"))
}

// A point without the index attribute has no partner.
func TestJoin_PointWithoutIndexIsCounted(t *testing.T) {
	h := newHarness(t, &Config{Joins: []Join{supplyJoin()}})

	got := h.run(build(nil, gaugeOf("printer.supply.level", "1", ip(50))))

	assert.Empty(t, got)
	assert.EqualValues(t, 1, h.counter(unjoined, "metric", "printer.supply.level"))
}

// A zero divisor gives no output and is counted with the divisor metric name.
func TestJoin_ZeroCapacityIsCounted(t *testing.T) {
	h := newHarness(t, &Config{Joins: []Join{supplyJoin()}})

	got := h.run(build(nil, supplyData(50, 0)...))

	assert.Empty(t, got)
	assert.EqualValues(t, 1, h.counter(unjoined, "metric", "printer.supply.capacity"))
}

// QNAP size 100 and free 40 give hw.logical_disk.usage 60 with the size point's attributes.
func TestJoin_QNAPUsageIsSizeMinusFree(t *testing.T) {
	h := newHarness(t, &Config{Joins: []Join{qnapJoin()}})
	md := build(map[string]string{"host.name": "nas-invented"},
		gaugeOf("qnap.volume.size", "By", ip(100, "volume.index", "1", "volume.name", "DataVol1")),
		gaugeOf("qnap.volume.free", "By", ip(40, "volume.index", "1")),
	)

	got := h.run(md)

	require.Len(t, got, 1)
	assert.Equal(t, "hw.logical_disk.usage", got[0].metric)
	assert.Equal(t, "By", got[0].unit)
	assert.Equal(t, 60.0, got[0].value)
	assert.True(t, got[0].isInt)
	assert.Equal(t, map[string]string{"volume.index": "1", "volume.name": "DataVol1"}, got[0].attrs)
	assert.Equal(t, "nas-invented", got[0].res["host.name"])
}

// Points of different resources never pair (one resource and one batch).
func TestJoin_ResourcesDoNotPair(t *testing.T) {
	h := newHarness(t, &Config{Joins: []Join{qnapJoin()}})
	md := build(nil, gaugeOf("qnap.volume.size", "By", ip(100, "volume.index", "1")))
	other := build(nil, gaugeOf("qnap.volume.free", "By", ip(40, "volume.index", "1")))
	other.ResourceMetrics().MoveAndAppendTo(md.ResourceMetrics())

	got := h.run(md)

	assert.Empty(t, got)
	assert.EqualValues(t, 1, h.counter(unjoined, "metric", "qnap.volume.size"))
	assert.EqualValues(t, 1, h.counter(unjoined, "metric", "qnap.volume.free"))
}

// Metrics that are not join inputs pass through untouched.
func TestJoin_OtherMetricsPass(t *testing.T) {
	h := newHarness(t, &Config{Joins: []Join{qnapJoin()}})
	md := build(nil,
		gaugeOf("qnap.volume.size", "By", ip(100, "volume.index", "1")),
		gaugeOf("qnap.volume.free", "By", ip(40, "volume.index", "1")),
		gaugeOf("other", "1", ip(5)),
	)

	got := h.run(md)

	require.Len(t, got, 2)
	assert.Len(t, named(got, "other"), 1)
	assert.Len(t, named(got, "hw.logical_disk.usage"), 1)
}

func TestJoin_Validate(t *testing.T) {
	bad := map[string]func(*Join){
		"no name":       func(j *Join) { j.Name = "" },
		"no first":      func(j *Join) { j.First.Metric = "" },
		"no second":     func(j *Join) { j.Second.Metric = "" },
		"same metric":   func(j *Join) { j.Second.Metric = j.First.Metric },
		"no index":      func(j *Join) { j.First.Index = "" },
		"bad operation": func(j *Join) { j.Operation = "sum" },
		"no target":     func(j *Join) { j.Target = "" },
		"unknown unit":  func(j *Join) { j.Unit = "furlong" },
	}
	for name, mutate := range bad {
		j := supplyJoin()
		mutate(&j)
		assert.Error(t, (&Config{Joins: []Join{j}}).Validate(), name)
	}
	assert.NoError(t, (&Config{Joins: []Join{supplyJoin(), qnapJoin()}}).Validate())
	assert.Error(t, (&Config{Joins: []Join{supplyJoin(), supplyJoin()}}).Validate(), "duplicate name")
}

// A join and a rule with an also list in one config: the join output stays, and the rule
// still gives both outputs for a point of another metric.
func TestJoin_WithAlsoRuleOnOtherMetric(t *testing.T) {
	rule := Rule{
		Name: "temp", Match: Match{Metric: "test.temp"}, Target: "hw.temperature",
		Also: []Also{{Target: "hw.temperature.copy"}},
	}
	h := newHarness(t, &Config{Joins: []Join{qnapJoin()}, Rules: []Rule{rule}})
	md := build(nil,
		gaugeOf("qnap.volume.size", "By", ip(100, "volume.index", "1")),
		gaugeOf("qnap.volume.free", "By", ip(40, "volume.index", "1")),
		gaugeOf("test.temp", "Cel", ip(31)),
	)

	got := h.run(md)

	require.Len(t, got, 3)
	assert.Len(t, named(got, "hw.logical_disk.usage"), 1)
	assert.Len(t, named(got, "hw.temperature"), 1)
	assert.Len(t, named(got, "hw.temperature.copy"), 1)
}
