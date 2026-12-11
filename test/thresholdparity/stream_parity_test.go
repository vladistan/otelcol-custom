// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package thresholdparity

import (
	"bufio"
	"context"
	"crypto/sha256"
	"fmt"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/pmetric"

	"github.com/vladistan/otelcol-custom/processor/thresholdprocessor"
	"github.com/vladistan/otelcol-custom/test/ottlparity"
)

// Directory of a private Linux process capture: file exporter output, one batch per line. Its
// content is private, so these tests log only metric names and counts.
const captureDirEnv = "OTEL_PARITY_PROCESS_CAPTURE_DIR"

// points is a multiset of data point digests for each metric name.
type points map[string]map[[sha256.Size]byte]int

func (p points) count(name string) int {
	n := 0
	for _, c := range p[name] {
		n += c
	}
	return n
}

func (p points) total() int {
	n := 0
	for name := range p {
		n += p.count(name)
	}
	return n
}

// missing counts the points of a metric that p holds more often than other does.
func (p points) missing(other points, name string) int {
	n := 0
	for id, c := range p[name] {
		n += max(c-other[name][id], 0)
	}
	return n
}

func attrText(m pcommon.Map) string {
	var kv []string
	m.Range(func(k string, v pcommon.Value) bool {
		kv = append(kv, fmt.Sprintf("%q=%s:%q", k, v.Type(), v.AsString()))
		return true
	})
	slices.Sort(kv)
	return strings.Join(kv, ",")
}

// intMetrics hold int points, so value_double reads 0 in their OTTL conditions and the OTTL drops
// them all. The component keeps those at or above the threshold.
var intMetrics = []string{"process.memory.usage", "process.memory.virtual"}

// add records each point that keep accepts, by metric name, type and unit, resource, scope and
// point attributes, timestamps, flags and value. A nil keep accepts every point.
func (p points) add(t *testing.T, md pmetric.Metrics, keep func(string, pmetric.NumberDataPoint) bool) {
	t.Helper()
	for _, rm := range md.ResourceMetrics().All() {
		res := attrText(rm.Resource().Attributes())
		for _, sm := range rm.ScopeMetrics().All() {
			for _, m := range sm.Metrics().All() {
				var dps pmetric.NumberDataPointSlice
				switch m.Type() {
				case pmetric.MetricTypeGauge:
					dps = m.Gauge().DataPoints()
				case pmetric.MetricTypeSum:
					dps = m.Sum().DataPoints()
				default:
					t.Fatalf("metric %s is not a gauge or a sum", m.Name())
				}
				if p[m.Name()] == nil {
					p[m.Name()] = map[[sha256.Size]byte]int{}
				}
				for _, dp := range dps.All() {
					if keep != nil && !keep(m.Name(), dp) {
						continue
					}
					id := fmt.Sprintf("%s|%s|%s|%s|%s|%s|%d|%d|%d|%s|%d|%g", res, sm.Scope().Name(),
						m.Type(), m.Unit(), attrText(sm.Scope().Attributes()), attrText(dp.Attributes()),
						dp.StartTimestamp(), dp.Timestamp(), dp.Flags(), dp.ValueType(), dp.IntValue(),
						dp.DoubleValue())
					p[m.Name()][sha256.Sum256([]byte(id))]++
				}
			}
		}
	}
}

// stream holds the points of a capture: as read, as each filter forwards them, and the intMetrics
// points that the input says are at or above their threshold.
type stream struct {
	in, byOTTL, byComp, atOrAbove points
}

// readStream runs each batch of a capture file through both filters. Errors are reported without
// their text, which could quote captured data.
func readStream(t *testing.T, file string, table map[string]float64, conds []string) stream {
	t.Helper()
	dir := os.Getenv(captureDirEnv)
	if dir == "" {
		t.Skip(captureDirEnv + " is not set")
	}
	f, err := os.Open(filepath.Join(dir, file))
	if err != nil {
		t.Fatalf("cannot open %s in the capture directory", file)
	}
	defer func() { assert.True(t, f.Close() == nil, "%s: close failed", file) }()

	ottl, err := ottlparity.OTTLFilterMetrics(conds...)
	require.NoError(t, err)
	comp := ottlparity.ComponentMetrics(thresholdprocessor.NewFactory(), &thresholdprocessor.Config{Thresholds: table})

	s := stream{in: points{}, byOTTL: points{}, byComp: points{}, atOrAbove: points{}}
	atOrAbove := func(name string, dp pmetric.NumberDataPoint) bool {
		th, hasRow := table[name]
		return hasRow && slices.Contains(intMetrics, name) &&
			dp.ValueType() == pmetric.NumberDataPointValueTypeInt && float64(dp.IntValue()) >= th
	}
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 64<<20)
	line := 0
	for sc.Scan() {
		line++
		md, err := (&pmetric.JSONUnmarshaler{}).UnmarshalMetrics(sc.Bytes())
		if err != nil {
			t.Fatalf("%s line %d: decode failed", file, line)
		}
		s.in.add(t, md, nil)
		s.atOrAbove.add(t, md, atOrAbove)
		for name := range s.in {
			if slices.Contains(intMetrics, name) {
				requireIntPoints(t, md, name)
			}
		}
		for _, side := range []struct {
			run ottlparity.MetricsProcessor
			out points
		}{{ottl, s.byOTTL}, {comp, s.byComp}} {
			batch := pmetric.NewMetrics()
			md.CopyTo(batch)
			out, err := side.run(context.Background(), batch)
			if err != nil {
				t.Fatalf("%s line %d: filter failed", file, line)
			}
			side.out.add(t, out, nil)
		}
	}
	if sc.Err() != nil {
		t.Fatalf("%s: read failed after line %d", file, line)
	}
	require.NotZero(t, s.in.total(), "%s holds no points", file)
	t.Logf("%s total: batches %d, in %d, OTTL dropped %.1f%%, component dropped %.1f%%", file, line,
		s.in.total(), dropShare(s.byOTTL.total(), s.in.total()), dropShare(s.byComp.total(), s.in.total()))
	return s
}

func requireIntPoints(t *testing.T, md pmetric.Metrics, name string) {
	t.Helper()
	other := points{}
	other.add(t, md, func(n string, dp pmetric.NumberDataPoint) bool {
		return n == name && dp.ValueType() != pmetric.NumberDataPointValueTypeInt
	})
	require.Zero(t, other.count(name), "%s: points that are not int", name)
}

func dropShare(kept, all int) float64 { return 100 * float64(all-kept) / float64(all) }

func assertSame(t *testing.T, want, got points, name, what string) {
	t.Helper()
	assert.Zero(t, want.missing(got, name), "%s: %s: points missing", name, what)
	assert.Zero(t, got.missing(want, name), "%s: %s: points added or changed", name, what)
}

// check asserts that the filters differ only on the intMetrics rows of the table.
func (s stream) check(t *testing.T, file string, table map[string]float64) {
	t.Helper()
	all := points{}
	for _, side := range []points{s.in, s.byOTTL, s.byComp} {
		for n := range side {
			all[n] = nil
		}
	}
	for _, n := range slices.Sorted(maps.Keys(all)) {
		_, hasRow := table[n]
		in := s.in.count(n)
		require.NotZero(t, in, "%s: metric is not in the input", n)
		t.Logf("%s %s: row %t, in %d, OTTL kept %d, component kept %d", file, n, hasRow, in,
			s.byOTTL.count(n), s.byComp.count(n))
		switch {
		case hasRow && slices.Contains(intMetrics, n):
			assert.Zero(t, s.byOTTL.count(n), "%s: the OTTL keeps no int point", n)
			assertSame(t, s.atOrAbove, s.byComp, n, "component against the input at or above the threshold")
		case hasRow:
			assertSame(t, s.byOTTL, s.byComp, n, "component against the OTTL")
		default:
			assertSame(t, s.in, s.byOTTL, n, "OTTL on a metric with no row")
			assertSame(t, s.in, s.byComp, n, "component on a metric with no row")
		}
	}
}

func TestStreamParity_LinuxProcess(t *testing.T) {
	s := readStream(t, "process.jsonl", linuxTable, linuxConds)

	s.check(t, "process.jsonl", linuxTable)
	for _, n := range intMetrics {
		assert.NotZero(t, s.atOrAbove.count(n), "%s: no point at or above the threshold", n)
		assert.Less(t, s.atOrAbove.count(n), s.in.count(n), "%s: no point below the threshold", n)
	}
	// The bound is on the share rounded to one decimal.
	share := math.Round(10*dropShare(s.byComp.total(), s.in.total())) / 10
	assert.GreaterOrEqual(t, share, 96.0, "component drop share")
	assert.LessOrEqual(t, share, 97.0, "component drop share")
}

// The Windows table runs over the Linux capture. The OTTL side is the conditions of the Windows
// sample config. A metric with a Linux row only has no Windows row and must pass.
func TestStreamParity_WindowsTableOnLinuxCapture(t *testing.T) {
	sample, err := os.ReadFile(filepath.Join("..", "configs", "windows-edge.yaml"))
	require.NoError(t, err)
	var conds []string
	for _, m := range condRow.FindAllStringSubmatch(string(sample), -1) {
		conds = append(conds, m[1])
	}
	require.Equal(t, windowsConds, conds, "conditions of the Windows sample config")
	s := readStream(t, "process.jsonl", windowsTable, conds)

	s.check(t, "process.jsonl", windowsTable)
	for n := range windowsTable {
		assert.NotZero(t, s.byComp.count(n), "%s: no point kept", n)
		assert.Less(t, s.byComp.count(n), s.in.count(n), "%s: no point dropped", n)
	}
}

// The hourly table has a row for process.uptime only, so the other captured metrics must pass.
func TestStreamParity_LinuxHourly(t *testing.T) {
	s := readStream(t, "process_hourly.jsonl", hourlyTable, hourlyConds)

	s.check(t, "process_hourly.jsonl", hourlyTable)
}
