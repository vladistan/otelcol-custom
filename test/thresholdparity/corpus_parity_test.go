// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package thresholdparity

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/pdata/pmetric"

	"github.com/vladistan/otelcol-custom/processor/thresholdprocessor"
	"github.com/vladistan/otelcol-custom/test/ottlparity"
)

const (
	corpusDirEnv  = "OTEL_PARITY_CORPUS_DIR"
	corpusFile    = "corpus-threshold.md"
	deployedNotes = "ottl-for-17.1.md"
)

// Metrics whose stored minimum is below the filter threshold. Another source writes them, so the
// stored minimum does not show what this filter keeps.
var otherSource = map[string]bool{"process.cpu.time": true, "process.disk.io": true}

var (
	minRow  = regexp.MustCompile(`(process\.[a-z_.]+) min ([0-9.]+)`)
	cgroupN = regexp.MustCompile(`cgroup\.pressure\.[a-z0-9_.]+`)
	condRow = regexp.MustCompile(`'(metric\.name == [^']+)'`)
)

type survivor struct {
	name  string
	value float64
}

func corpusDir(t *testing.T) string {
	t.Helper()
	dir := os.Getenv(corpusDirEnv)
	if dir == "" {
		t.Skip(corpusDirEnv + " is not set")
	}
	return dir
}

func readCorpus(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(corpusDir(t), name))
	require.NoError(t, err)
	return string(b)
}

// parseSurvivors lists the lowest stored value of each process metric named in the text.
func parseSurvivors(t *testing.T, text string) []survivor {
	t.Helper()
	var out []survivor
	for _, m := range minRow.FindAllStringSubmatch(text, -1) {
		v, err := strconv.ParseFloat(m[2], 64)
		require.NoError(t, err)
		out = append(out, survivor{m[1], v})
	}
	return out
}

func survivorInput(s survivor) pmetric.Metrics {
	md := pmetric.NewMetrics()
	rm := newResource(md, "stored")
	p := dbl(s.value)
	if s.name == "process.disk.io" {
		p = integer(int64(s.value))
	}
	switch s.name {
	case "process.cpu.time", "process.disk.io":
		addSum(rm, s.name, p)
	default:
		addGauge(rm, s.name, p)
	}
	return md
}

func kept(t *testing.T, p ottlparity.MetricsProcessor, in pmetric.Metrics) int {
	t.Helper()
	out, err := p(context.Background(), in)
	require.NoError(t, err)
	return out.DataPointCount()
}

func TestCorpus_StoredPointsSurviveBothFilters(t *testing.T) {
	rows := parseSurvivors(t, readCorpus(t, corpusFile))
	require.NotEmpty(t, rows)
	table := map[string]float64{}
	for k, v := range linuxTable {
		table[k] = v
	}
	table["process.uptime"] = 1800
	conds := append(append([]string{}, linuxConds...), hourlyConds...)
	ottl, err := ottlparity.OTTLFilterMetrics(conds...)
	require.NoError(t, err)
	comp := ottlparity.ComponentMetrics(thresholdprocessor.NewFactory(), &thresholdprocessor.Config{Thresholds: table})

	var agreed, confirmed, conflicts int
	for _, s := range rows {
		in := survivorInput(s)
		diffs, err := ottlparity.CompareMetrics(context.Background(), ottl, comp, in)
		require.NoError(t, err)
		require.Empty(t, diffs, "OTTL and component disagree on %s=%v", s.name, s.value)
		agreed++

		if otherSource[s.name] {
			require.Zero(t, kept(t, comp, survivorInput(s)), "%s", s.name)
			conflicts++
			continue
		}
		require.Equal(t, 1, kept(t, ottl, survivorInput(s)), "OTTL dropped %s=%v", s.name, s.value)
		require.Equal(t, 1, kept(t, comp, survivorInput(s)), "component dropped %s=%v", s.name, s.value)
		confirmed++
	}
	t.Logf("rows %d, agreed %d, survivors confirmed %d, stored below threshold (other source) %d",
		len(rows), agreed, confirmed, conflicts)
}

func TestCorpus_BelowThresholdNeighborsDropped(t *testing.T) {
	rows := parseSurvivors(t, readCorpus(t, corpusFile))
	table := map[string]float64{"process.uptime": 1800}
	for k, v := range linuxTable {
		table[k] = v
	}
	conds := append(append([]string{}, linuxConds...), hourlyConds...)
	ottl, err := ottlparity.OTTLFilterMetrics(conds...)
	require.NoError(t, err)
	comp := ottlparity.ComponentMetrics(thresholdprocessor.NewFactory(), &thresholdprocessor.Config{Thresholds: table})

	seen := map[string]bool{}
	for _, s := range rows {
		if seen[s.name] {
			continue
		}
		seen[s.name] = true
		th := table[s.name]
		below := survivor{s.name, th * 0.999}
		if s.name == "process.disk.io" {
			below.value = th - 1
		}
		require.Zero(t, kept(t, ottl, survivorInput(below)), "OTTL kept %s=%v", s.name, below.value)
		require.Zero(t, kept(t, comp, survivorInput(below)), "component kept %s=%v", s.name, below.value)
	}
	require.NotEmpty(t, seen)
	t.Logf("distinct metrics with a below-threshold neighbor dropped by both: %d", len(seen))
}

func TestCorpus_CgroupPressureNamesAreKept(t *testing.T) {
	names := cgroupN.FindAllString(readCorpus(t, corpusFile), -1)
	require.NotEmpty(t, names)
	ottl, err := ottlparity.OTTLFilterMetricsByMetric(psiCond)
	require.NoError(t, err)
	comp := ottlparity.ComponentMetrics(thresholdprocessor.NewFactory(), &thresholdprocessor.Config{DropCgroupPressure: true})

	for _, n := range names {
		md := pmetric.NewMetrics()
		addGauge(newResource(md, "psi"), n, dbl(1.5))
		cp := pmetric.NewMetrics()
		md.CopyTo(cp)
		require.Equal(t, 1, kept(t, ottl, md), "OTTL dropped %s", n)
		require.Equal(t, 1, kept(t, comp, cp), "component dropped %s", n)
	}
	t.Logf("stored pressure names kept by both: %d", len(names))
}

func TestCorpus_DeployedConditionsEqualTheTests(t *testing.T) {
	var got []string
	for _, m := range condRow.FindAllStringSubmatch(readCorpus(t, deployedNotes), -1) {
		got = append(got, m[1])
	}
	want := append(append([]string{}, linuxConds...), hourlyConds...)
	sort.Strings(got)
	sort.Strings(want)
	// The windows role repeats two of the linux conditions; compare the distinct set.
	require.Equal(t, strings.Join(dedupe(want), "\n"), strings.Join(dedupe(got), "\n"))
}

func dedupe(in []string) []string {
	var out []string
	for i, s := range in {
		if i == 0 || s != in[i-1] {
			out = append(out, s)
		}
	}
	return out
}
