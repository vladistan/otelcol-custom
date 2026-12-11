// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// Package thresholdparity compares the deployed OTTL filter conditions with the threshold
// processor. The processor is driven through its public factory only.
package thresholdparity

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/processor/processortest"

	"github.com/vladistan/otelcol-custom/processor/thresholdprocessor"
)

// Tables of the process pipelines, as a config would write them.
var (
	linuxTable = map[string]float64{
		"process.memory.usage":       52428800,
		"process.memory.virtual":     157286400,
		"process.memory.utilization": 0.02,
		"process.cpu.utilization":    0.001,
		"process.cpu.time":           60.0,
		"process.disk.io":            1048576,
	}
	windowsTable = map[string]float64{
		"process.memory.usage":    52428800,
		"process.cpu.utilization": 0.001,
	}
	hourlyTable = map[string]float64{"process.uptime": 1800}
)

// pt is one data point: a double or an int value and its attributes.
type pt struct {
	f     float64
	i     int64
	isInt bool
	attrs map[string]string
}

func dbl(v float64) pt   { return pt{f: v} }
func integer(v int64) pt { return pt{i: v, isInt: true} }

func fill(dps pmetric.NumberDataPointSlice, pts []pt) {
	for _, p := range pts {
		dp := dps.AppendEmpty()
		if p.isInt {
			dp.SetIntValue(p.i)
		} else {
			dp.SetDoubleValue(p.f)
		}
		for k, v := range p.attrs {
			dp.Attributes().PutStr(k, v)
		}
	}
}

// addGauge appends a gauge metric in a new scope of the resource.
func addGauge(rm pmetric.ResourceMetrics, name string, pts ...pt) {
	m := rm.ScopeMetrics().AppendEmpty().Metrics().AppendEmpty()
	m.SetName(name)
	fill(m.SetEmptyGauge().DataPoints(), pts)
}

func addSum(rm pmetric.ResourceMetrics, name string, pts ...pt) {
	m := rm.ScopeMetrics().AppendEmpty().Metrics().AppendEmpty()
	m.SetName(name)
	s := m.SetEmptySum()
	s.SetIsMonotonic(true)
	fill(s.DataPoints(), pts)
}

func newResource(md pmetric.Metrics, name string) pmetric.ResourceMetrics {
	rm := md.ResourceMetrics().AppendEmpty()
	rm.Resource().Attributes().PutStr("process.executable.name", name)
	return rm
}

func pressure(rm pmetric.ResourceMetrics, name string, attrs map[string]string, v float64) {
	p := dbl(v)
	p.attrs = attrs
	addGauge(rm, name, p)
}

// run sends the input through a processor built from cfg and returns what it forwards.
func run(t testing.TB, cfg *thresholdprocessor.Config, in pmetric.Metrics) pmetric.Metrics {
	t.Helper()
	f := thresholdprocessor.NewFactory()
	sink := new(consumertest.MetricsSink)
	p, err := f.CreateMetrics(context.Background(), processortest.NewNopSettings(f.Type()), cfg, sink)
	require.NoError(t, err)
	require.NoError(t, p.ConsumeMetrics(context.Background(), in))
	out := pmetric.NewMetrics()
	for _, m := range sink.AllMetrics() {
		m.ResourceMetrics().MoveAndAppendTo(out.ResourceMetrics())
	}
	return out
}
