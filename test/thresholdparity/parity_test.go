// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package thresholdparity

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/pdata/pmetric"

	"github.com/vladistan/otelcol-custom/processor/thresholdprocessor"
	"github.com/vladistan/otelcol-custom/test/ottlparity"
)

// The deployed edge conditions, word for word. The disk.io row tests value_int.
var (
	linuxConds = []string{
		`metric.name == "process.memory.usage" and value_double < 52428800.0`,
		`metric.name == "process.memory.virtual" and value_double < 157286400.0`,
		`metric.name == "process.memory.utilization" and value_double < 0.02`,
		`metric.name == "process.cpu.utilization" and value_double < 0.001`,
		`metric.name == "process.cpu.time" and value_double < 60.0`,
		`metric.name == "process.disk.io" and value_int < 1048576`,
	}
	windowsConds = []string{linuxConds[0], linuxConds[3]}
	hourlyConds  = []string{`metric.name == "process.uptime" and value_double < 1800.0`}
)

// psiCond is the metric-context condition of the cgroup pressure pipeline.
const psiCond = `IsMatch(name, "^system\\.pressure\\.")`

// capture is a stream shaped like a process scrape: many small processes below every threshold and a
// few above. Process names and values are invented.
func capture(withInts bool) pmetric.Metrics {
	md := pmetric.NewMetrics()
	for i := 0; i < 100; i++ {
		rm := newResource(md, fmt.Sprintf("proc%03d", i))
		busy := i%14 == 0
		scale := 0.001
		if busy {
			scale = 100
		}
		addGauge(rm, "process.memory.usage", dbl(5e7*scale*10))
		addGauge(rm, "process.cpu.utilization", dbl(0.0005*scale))
		addGauge(rm, "process.memory.utilization", dbl(0.01*scale))
		addSum(rm, "process.cpu.time", dbl(30*scale))
		addSum(rm, "process.disk.io", integer(int64(1e6*scale)))
		addGauge(rm, "process.memory.virtual", dbl(1.5e8*scale))
		if withInts {
			addGauge(rm, "process.memory.usage", integer(int64(5e7*scale*10)))
		}
	}
	return md
}

func uptimes() pmetric.Metrics {
	md := pmetric.NewMetrics()
	for i := 0; i < 100; i++ {
		rm := newResource(md, fmt.Sprintf("proc%03d", i))
		addGauge(rm, "process.uptime", dbl(1700+float64(i)*3))
		addGauge(rm, "process.threads", dbl(1))
	}
	return md
}

func boundaryInput(table map[string]float64) pmetric.Metrics {
	md := pmetric.NewMetrics()
	rm := newResource(md, "edge")
	for n, th := range table {
		if n == "process.disk.io" {
			addGauge(rm, n, integer(int64(th)-1), integer(int64(th)), integer(int64(th)+1))
			continue
		}
		addGauge(rm, n, dbl(th*0.999), dbl(th), dbl(th*1.001))
	}
	return md
}

func parity(t *testing.T, table map[string]float64, conds []string, in pmetric.Metrics, approved ...string) {
	t.Helper()
	ottl, err := ottlparity.OTTLFilterMetrics(conds...)
	require.NoError(t, err)
	comp := ottlparity.ComponentMetrics(thresholdprocessor.NewFactory(), &thresholdprocessor.Config{Thresholds: table})

	diffs, err := ottlparity.CompareMetrics(context.Background(), ottl, comp, in)

	require.NoError(t, err)
	ottlparity.Check(t, diffs, approved)
}

func TestParity_WindowsTable(t *testing.T) {
	parity(t, windowsTable, windowsConds, capture(false))
	parity(t, windowsTable, windowsConds, boundaryInput(windowsTable))
}

func TestParity_LinuxTable(t *testing.T) {
	parity(t, linuxTable, linuxConds, capture(false))
	parity(t, linuxTable, linuxConds, boundaryInput(linuxTable))
}

func TestParity_HourlyTable(t *testing.T) {
	parity(t, hourlyTable, hourlyConds, uptimes())
	parity(t, hourlyTable, hourlyConds, boundaryInput(hourlyTable))
}

func TestParity_CapturedStream_SameKeptPoints(t *testing.T) {
	in := capture(false)
	total := in.DataPointCount()
	out := run(t, &thresholdprocessor.Config{Thresholds: linuxTable}, capture(false))

	require.Less(t, out.DataPointCount(), total/10)
	parity(t, linuxTable, linuxConds, in)
}

func TestParity_PressureCgroupPipeline(t *testing.T) {
	md := pmetric.NewMetrics()
	rm := newResource(md, "psi")
	pressure(rm, "system.pressure.cpu.some.avg10", map[string]string{"cgroup.path": "a.slice"}, 1.5)
	pressure(rm, "system.pressure.memory.full.total", map[string]string{"cgroup.path": "a.slice"}, 7)
	pressure(rm, "cgroup.pressure.cpu.some.avg10", map[string]string{"cgroup.path": "a.slice"}, 1.5)
	pressure(rm, "system.cpu.load_average.1m", nil, 1)
	ottl, err := ottlparity.OTTLFilterMetricsByMetric(psiCond)
	require.NoError(t, err)
	comp := ottlparity.ComponentMetrics(thresholdprocessor.NewFactory(), &thresholdprocessor.Config{DropCgroupPressure: true})

	diffs, err := ottlparity.CompareMetrics(context.Background(), ottl, comp, md)

	require.NoError(t, err)
	ottlparity.Check(t, diffs, nil)
}

func TestParity_DiskIOInt_NoDifference(t *testing.T) {
	md := pmetric.NewMetrics()
	addGauge(newResource(md, "io"), "process.disk.io", integer(1048575), integer(1048576), integer(1048577))

	parity(t, linuxTable, linuxConds, md)
}

// The deployed conditions other than disk.io test value_double, and value_double of an int point is
// 0, so the OTTL drops every int point of those metrics. The component compares the int value itself.
func TestParity_IntPoints_DifferByDesign(t *testing.T) {
	md := pmetric.NewMetrics()
	addGauge(newResource(md, "big"), "process.memory.usage", integer(900000000))

	parity(t, windowsTable, windowsConds, md,
		"resource[0].scope[0].metric[0].points",
		"resource[0].scope[0].metric[0].point[0].value",
		"resource[0].scope[0].metric[0].name",
		"resource[0].scope[0].metric[0].unit",
		"resource[0].scope[0].metric[0].type",
		"resource[0].attr.process.executable.name")
}

func TestMigrationSnippet_ReadmeBlockIsTheOTTL(t *testing.T) {
	doc, err := os.ReadFile(filepath.Join("..", "..", "processor", "thresholdprocessor", "README.md"))
	require.NoError(t, err)

	snippet, err := ottlparity.MigrationSnippet(string(doc))

	require.NoError(t, err)
	for _, c := range append(append(append([]string{}, linuxConds...), hourlyConds...), psiCond) {
		require.Contains(t, snippet, c)
	}
}
