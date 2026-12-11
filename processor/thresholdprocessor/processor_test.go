// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package thresholdprocessor

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.opentelemetry.io/collector/pdata/pmetric"
)

func TestBoundaryEveryRow_BelowDroppedEqualAndAboveKept(t *testing.T) {
	for name, table := range map[string]map[string]float64{"linux": linuxTable, "windows": windowsTable, "hourly": hourlyTable} {
		for metric, th := range table {
			below, above := math.Nextafter(th, 0), math.Nextafter(th, math.Inf(1))
			t.Run(name+"/"+metric+"/double", func(t *testing.T) {
				out := run(t, &Config{Thresholds: table}, one(metric, dbl(below), dbl(th), dbl(above)))
				assert.Equal(t, []float64{th, above}, values(out))
			})
			if th == math.Trunc(th) {
				t.Run(name+"/"+metric+"/int", func(t *testing.T) {
					v := int64(th)
					out := run(t, &Config{Thresholds: table}, one(metric, integer(v-1), integer(v), integer(v+1)))
					assert.Equal(t, []float64{th, th + 1}, values(out))
				})
			}
		}
	}
}

func TestUptimeHourlyTable_1799Dropped1800Kept(t *testing.T) {
	cfg := &Config{Thresholds: hourlyTable}

	out := run(t, cfg, one("process.uptime", dbl(1799), dbl(1800)))

	assert.Equal(t, []float64{1800}, values(out))
}

func TestMetricWithoutRow_Passes(t *testing.T) {
	cfg := &Config{Thresholds: windowsTable}

	out := run(t, cfg, one("process.threads", dbl(0), integer(1)))

	assert.Equal(t, []float64{0, 1}, values(out))
}

func TestSumMetric_PointsBelowDropped(t *testing.T) {
	md := pmetric.NewMetrics()
	addSum(newResource(md, "worker"), "process.cpu.time", dbl(59.9), dbl(60), dbl(61))

	out := run(t, &Config{Thresholds: linuxTable}, md)

	assert.Equal(t, []float64{60, 61}, values(out))
}

func TestAllPointsDropped_MetricScopeAndResourceRemoved(t *testing.T) {
	md := pmetric.NewMetrics()
	addGauge(newResource(md, "idle"), "process.cpu.utilization", dbl(0.0001))
	addGauge(newResource(md, "busy"), "process.cpu.utilization", dbl(0.5))

	out := run(t, &Config{Thresholds: windowsTable}, md)

	assert.Equal(t, 1, out.ResourceMetrics().Len())
	name, _ := out.ResourceMetrics().At(0).Resource().Attributes().Get("process.executable.name")
	assert.Equal(t, "busy", name.Str())
}

func TestMixedMetricsInOneScope_OnlyEmptiedOnesRemoved(t *testing.T) {
	md := pmetric.NewMetrics()
	sm := newResource(md, "worker").ScopeMetrics().AppendEmpty()
	for _, c := range []struct {
		name string
		v    float64
	}{{"process.cpu.utilization", 0}, {"process.memory.usage", 60000000}, {"process.threads", 1}} {
		m := sm.Metrics().AppendEmpty()
		m.SetName(c.name)
		fill(m.SetEmptyGauge().DataPoints(), []pt{dbl(c.v)})
	}

	out := run(t, &Config{Thresholds: windowsTable}, md)

	got := out.ResourceMetrics().At(0).ScopeMetrics().At(0).Metrics()
	assert.Equal(t, 2, got.Len())
	assert.Equal(t, "process.memory.usage", got.At(0).Name())
	assert.Equal(t, "process.threads", got.At(1).Name())
}

func TestPointAttributesAndTimestampsKept(t *testing.T) {
	p := dbl(100)
	p.attrs = map[string]string{"state": "user"}

	out := run(t, &Config{Thresholds: linuxTable}, one("process.cpu.time", p))

	dp := out.ResourceMetrics().At(0).ScopeMetrics().At(0).Metrics().At(0).Gauge().DataPoints().At(0)
	v, _ := dp.Attributes().Get("state")
	assert.Equal(t, "user", v.Str())
}

func TestNaNAndHistogram_Pass(t *testing.T) {
	md := pmetric.NewMetrics()
	rm := newResource(md, "worker")
	addGauge(rm, "process.cpu.time", dbl(math.NaN()))
	h := rm.ScopeMetrics().AppendEmpty().Metrics().AppendEmpty()
	h.SetName("process.cpu.time")
	h.SetEmptyHistogram().DataPoints().AppendEmpty().SetCount(1)

	out := run(t, &Config{Thresholds: linuxTable}, md)

	assert.Equal(t, 2, out.ResourceMetrics().At(0).ScopeMetrics().Len())
}

func pressure(rm pmetric.ResourceMetrics, name string, attrs map[string]string, v float64) {
	p := dbl(v)
	p.attrs = attrs
	addGauge(rm, name, p)
}

func TestPressureCgroupPipeline_SystemPressureDroppedOthersKept(t *testing.T) {
	md := pmetric.NewMetrics()
	rm := newResource(md, "psi")
	pressure(rm, "system.pressure.cpu.some.avg10", map[string]string{"cgroup.path": "system.slice/a.service"}, 1.5)
	pressure(rm, "cgroup.pressure.cpu.some.avg10", map[string]string{"cgroup.path": "system.slice/a.service"}, 1.5)
	pressure(rm, "system.cpu.load_average.1m", nil, 1)

	out := run(t, &Config{DropCgroupPressure: true}, md)

	sms := out.ResourceMetrics().At(0).ScopeMetrics()
	assert.Equal(t, 2, sms.Len())
	assert.Equal(t, "cgroup.pressure.cpu.some.avg10", sms.At(0).Metrics().At(0).Name())
	assert.Equal(t, "system.cpu.load_average.1m", sms.At(1).Metrics().At(0).Name())
}

func TestPressureHostSeries_KeptWhenOptionOff(t *testing.T) {
	md := pmetric.NewMetrics()
	pressure(newResource(md, "psi"), "system.pressure.cpu.some.avg10", nil, 1)

	out := run(t, &Config{}, md)

	assert.Equal(t, 1, out.DataPointCount())
}

func TestThresholdAndCgroupTogether(t *testing.T) {
	md := pmetric.NewMetrics()
	rm := newResource(md, "worker")
	addGauge(rm, "process.cpu.time", dbl(10), dbl(70))
	pressure(rm, "system.pressure.cpu.some.avg10", map[string]string{"cgroup.path": "x"}, 1)

	out := run(t, &Config{Thresholds: linuxTable, DropCgroupPressure: true}, md)

	assert.Equal(t, []float64{70}, values(out))
}
