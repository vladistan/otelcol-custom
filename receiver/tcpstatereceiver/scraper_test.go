// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package tcpstatereceiver

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

type fakeSource struct {
	socks       []socket
	sockErr     error
	first, last int
	rangeErr    error
}

func (f *fakeSource) sockets() ([]socket, error)   { return f.socks, f.sockErr }
func (f *fakeSource) portRange() (int, int, error) { return f.first, f.last, f.rangeErr }
func newFake(first, last int, socks ...socket) *fakeSource {
	return &fakeSource{socks: socks, first: first, last: last}
}

func observed() (*zap.Logger, *observer.ObservedLogs) {
	core, logs := observer.New(zapcore.DebugLevel)
	return zap.New(core), logs
}

func scrapeOnce(t *testing.T, src source) (pmetric.Metrics, *observer.ObservedLogs) {
	t.Helper()
	logger, logs := observed()
	md, err := newScraper(logger, src).scrape(context.Background())
	require.NoError(t, err)
	return md, logs
}

func metricByName(md pmetric.Metrics, name string) (pmetric.Metric, bool) {
	for i := 0; i < md.ResourceMetrics().Len(); i++ {
		sms := md.ResourceMetrics().At(i).ScopeMetrics()
		for j := 0; j < sms.Len(); j++ {
			ms := sms.At(j).Metrics()
			for k := 0; k < ms.Len(); k++ {
				if ms.At(k).Name() == name {
					return ms.At(k), true
				}
			}
		}
	}
	return pmetric.Metric{}, false
}

func scalar(t *testing.T, md pmetric.Metrics, name string) int64 {
	t.Helper()
	m, ok := metricByName(md, name)
	require.True(t, ok, "metric %s missing", name)
	require.Equal(t, pmetric.MetricTypeGauge, m.Type(), name)
	require.Equal(t, 1, m.Gauge().DataPoints().Len(), name)
	return m.Gauge().DataPoints().At(0).IntValue()
}

func connections(t *testing.T, md pmetric.Metrics) map[string]int64 {
	t.Helper()
	m, ok := metricByName(md, "system.network.tcp.connections")
	require.True(t, ok, "connections metric missing")
	assert.Equal(t, "{connection}", m.Unit())
	require.Equal(t, pmetric.MetricTypeGauge, m.Type())
	out := map[string]int64{}
	dps := m.Gauge().DataPoints()
	for i := 0; i < dps.Len(); i++ {
		state, ok := dps.At(i).Attributes().Get("state")
		require.True(t, ok)
		_, dup := out[state.Str()]
		assert.False(t, dup, "state %s has two points", state.Str())
		out[state.Str()] = dps.At(i).IntValue()
	}
	return out
}

func TestScrape_EveryKnownStateHasAPointAndAbsentStatesAreZero(t *testing.T) {
	md, _ := scrapeOnce(t, newFake(32768, 60999, socket{"established", 40000}, socket{"time_wait", 40001}))

	got := connections(t, md)

	assert.Equal(t, map[string]int64{
		"established": 1, "syn_sent": 0, "syn_recv": 0, "fin_wait1": 0, "fin_wait2": 0, "time_wait": 1,
		"close": 0, "close_wait": 0, "last_ack": 0, "listen": 0, "closing": 0,
	}, got)
	for state := range got {
		assert.Equal(t, state, strings.ToLower(state), "state names are lowercase")
	}
	assert.Contains(t, got, "time_wait")
}

func TestScrape_UnknownStateGetsAPointOnlyWhenASocketHasIt(t *testing.T) {
	without, _ := scrapeOnce(t, newFake(1, 10))
	with, _ := scrapeOnce(t, newFake(1, 10, socket{"unknown", 5}))

	assert.NotContains(t, connections(t, without), "unknown")
	assert.Equal(t, int64(1), connections(t, with)["unknown"])
}

func TestScrape_RangeAndPortsInUse_EachPortCountsOnce(t *testing.T) {
	md, logs := scrapeOnce(t, newFake(32768, 60999,
		socket{"established", 32768}, socket{"established", 40000}, socket{"time_wait", 40000}, socket{"listen", 22}))

	assert.Equal(t, int64(28232), scalar(t, md, "system.network.tcp.ephemeral.range"))
	assert.Equal(t, int64(2), scalar(t, md, "system.network.tcp.ephemeral.in_use"))
	assert.Equal(t, int64(28230), scalar(t, md, "system.network.tcp.ephemeral.available"))
	assert.Zero(t, logs.Len(), "a good scrape logs nothing")
}

func TestScrape_RangeBoundsAreInclusive(t *testing.T) {
	md, _ := scrapeOnce(t, newFake(100, 200,
		socket{"listen", 99}, socket{"listen", 100}, socket{"listen", 200}, socket{"listen", 201}))

	assert.Equal(t, int64(2), scalar(t, md, "system.network.tcp.ephemeral.in_use"))
	assert.Equal(t, int64(99), scalar(t, md, "system.network.tcp.ephemeral.available"))
}

func TestScrape_UnitsAndNames(t *testing.T) {
	md, _ := scrapeOnce(t, newFake(49152, 65535, socket{"listen", 50000}))

	for _, name := range []string{"range", "in_use", "available"} {
		m, ok := metricByName(md, "system.network.tcp.ephemeral."+name)
		require.True(t, ok, name)
		assert.Equal(t, "{port}", m.Unit(), name)
	}
	assert.Equal(t, int64(16384), scalar(t, md, "system.network.tcp.ephemeral.range"))
}

func TestScrape_ProcFixtureEndToEnd(t *testing.T) {
	md, _ := scrapeOnce(t, &procSource{root: fixtureRoot})

	got := connections(t, md)
	assert.Equal(t, int64(3), got["established"])
	assert.Equal(t, int64(3), got["listen"])
	assert.Equal(t, int64(1), got["time_wait"])
	assert.Equal(t, int64(1), got["close_wait"])
	assert.Equal(t, int64(0), got["syn_sent"])
	assert.Equal(t, int64(28232), scalar(t, md, "system.network.tcp.ephemeral.range"))
	assert.Equal(t, int64(4), scalar(t, md, "system.network.tcp.ephemeral.in_use"), "ports 32768 and 40000 to 40002")
}

func TestScrape_FailedRangeRead_NoRangePointsOneWarnAndTheCountsStay(t *testing.T) {
	src := newFake(0, 0, socket{"established", 40000})
	src.rangeErr = errors.New("range unreadable")
	logger, logs := observed()
	sc := newScraper(logger, src)

	var md pmetric.Metrics
	for range 3 {
		var err error
		md, err = sc.scrape(context.Background())
		require.NoError(t, err)
	}

	assert.Equal(t, int64(1), connections(t, md)["established"])
	for _, name := range []string{"range", "in_use", "available"} {
		_, ok := metricByName(md, "system.network.tcp.ephemeral."+name)
		assert.False(t, ok, "%s must be absent", name)
	}
	assert.Equal(t, 1, logs.FilterLevelExact(zapcore.WarnLevel).Len(), "one WARN for three failing scrapes")
}

func TestScrape_FailedSocketRead_NoConnectionPointsNoInUseOneWarn(t *testing.T) {
	src := newFake(49152, 65535)
	src.sockErr = errors.New("pcb list unreadable")
	logger, logs := observed()
	sc := newScraper(logger, src)

	var md pmetric.Metrics
	for range 3 {
		var err error
		md, err = sc.scrape(context.Background())
		require.NoError(t, err)
	}

	_, ok := metricByName(md, "system.network.tcp.connections")
	assert.False(t, ok, "no connection points")
	_, ok = metricByName(md, "system.network.tcp.ephemeral.in_use")
	assert.False(t, ok, "in_use needs the sockets")
	assert.Equal(t, int64(16384), scalar(t, md, "system.network.tcp.ephemeral.range"), "the range does not need the sockets")
	assert.Equal(t, 1, logs.FilterLevelExact(zapcore.WarnLevel).Len(), "one WARN for three failing scrapes")
}

func TestScrape_WarnsAgainAfterTheReadRecovers(t *testing.T) {
	src := newFake(1, 10)
	src.sockErr = errors.New("down")
	logger, logs := observed()
	sc := newScraper(logger, src)

	_, _ = sc.scrape(context.Background())
	src.sockErr = nil
	_, _ = sc.scrape(context.Background())
	src.sockErr = errors.New("down again")
	_, _ = sc.scrape(context.Background())

	assert.Equal(t, 2, logs.FilterLevelExact(zapcore.WarnLevel).Len(), "one WARN per failure run")
}

func TestScrape_NothingReadable_GivesNoMetrics(t *testing.T) {
	src := &fakeSource{sockErr: errors.New("a"), rangeErr: errors.New("b")}

	md, logs := scrapeOnce(t, src)

	assert.Zero(t, md.ResourceMetrics().Len())
	assert.Equal(t, 2, logs.FilterLevelExact(zapcore.WarnLevel).Len(), "one WARN for each failed read")
}

func TestScrape_CancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := newScraper(zap.NewNop(), newFake(1, 10)).scrape(ctx)

	assert.ErrorIs(t, err, context.Canceled)
}

type truncatingSource struct {
	fakeSource
	truncated bool
}

func (f *truncatingSource) tableTruncated() bool { return f.truncated }

func TestScrape_TruncatedTable_KeepsTheCountsAndWarnsOncePerRun(t *testing.T) {
	src := &truncatingSource{fakeSource: *newFake(32768, 60999, socket{state: "established", port: 40000}), truncated: true}
	logger, logs := observed()
	s := newScraper(logger, src)

	md, err := s.scrape(context.Background())
	require.NoError(t, err)
	_, err = s.scrape(context.Background())
	require.NoError(t, err)

	assert.Equal(t, int64(1), connections(t, md)["established"], "the counts of the part that was read stay")
	assert.Equal(t, int64(1), scalar(t, md, "system.network.tcp.ephemeral.in_use"))
	assert.Equal(t, 1, logs.FilterLevelExact(zapcore.WarnLevel).Len(), "one warning for two truncated scrapes")

	src.truncated = false
	_, err = s.scrape(context.Background())
	require.NoError(t, err)
	src.truncated = true
	_, err = s.scrape(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 2, logs.FilterLevelExact(zapcore.WarnLevel).Len(), "a new run of truncation warns again")
}
