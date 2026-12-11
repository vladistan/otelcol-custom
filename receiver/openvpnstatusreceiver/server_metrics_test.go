// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package openvpnstatusreceiver

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.uber.org/zap/zapcore"
)

// metricNames lists the metric names of one batch.
func metricNames(md pmetric.Metrics) []string {
	var names []string
	ms := md.ResourceMetrics().At(0).ScopeMetrics().At(0).Metrics()
	for i := range ms.Len() {
		names = append(names, ms.At(i).Name())
	}
	return names
}

func hasClientSeries(md pmetric.Metrics) bool {
	for _, name := range metricNames(md) {
		if strings.HasPrefix(name, "openvpn.client.") {
			return true
		}
	}
	return false
}

// clientBatches counts the batches that carry per-client series.
func (h *metricsHarness) clientBatches() int {
	n := 0
	for _, md := range h.sink.AllMetrics() {
		if hasClientSeries(md) {
			n++
		}
	}
	return n
}

// clientPoints counts the data points of the per-client series in a sink.
func clientPoints(sink *consumertest.MetricsSink) int {
	n := 0
	for _, md := range sink.AllMetrics() {
		ms := md.ResourceMetrics().At(0).ScopeMetrics().At(0).Metrics()
		for i := range ms.Len() {
			if strings.HasPrefix(ms.At(i).Name(), "openvpn.client.") {
				n += pointCount(ms.At(i))
			}
		}
	}
	return n
}

func pointCount(m pmetric.Metric) int {
	switch m.Type() {
	case pmetric.MetricTypeSum:
		return m.Sum().DataPoints().Len()
	case pmetric.MetricTypeGauge:
		return m.Gauge().DataPoints().Len()
	}
	return 0
}

func (h *metricsHarness) clientPoints() int { return clientPoints(h.sink) }

// last returns the last batch.
func (h *metricsHarness) last(t *testing.T) pmetric.Metrics {
	t.Helper()
	all := h.sink.AllMetrics()
	require.NotEmpty(t, all)
	return all[len(all)-1]
}

// serverGauge returns the one point of a server gauge in the last batch.
func (h *metricsHarness) serverGauge(t *testing.T, name string) int64 {
	t.Helper()
	m := h.metric(t, name)
	require.Equal(t, pmetric.MetricTypeGauge, m.Type(), name)
	require.Equal(t, 1, m.Gauge().DataPoints().Len(), name)
	return m.Gauge().DataPoints().At(0).IntValue()
}

func TestServerMetricsFreshFileIsUp(t *testing.T) {
	h := newMetricsHarness(t)
	h.writeFixture(t, "v1-two-clients.txt")

	h.poll()

	assert.Equal(t, int64(1), h.serverGauge(t, serverUpMetric))
	assert.Equal(t, int64(2), h.serverGauge(t, serverClientsMetric))
}

func TestServerMetricsStatusAgeIsTheAgeOfTheUpdatedLine(t *testing.T) {
	h := newMetricsHarness(t)
	h.writeFixture(t, "v1-two-clients.txt")
	h.setClock(localTime(t, "2026-11-13 10:00:30"))

	h.poll()

	assert.Equal(t, int64(30), h.serverGauge(t, serverStatusAgeMetric))
	assert.Equal(t, "s", h.metric(t, serverStatusAgeMetric).Unit())
}

func TestServerMetricsStatusAgeReadsTheEpochOfAVersion2File(t *testing.T) {
	h := newMetricsHarness(t)
	h.writeFixture(t, "v2-csv.txt")
	h.setClock(time.Unix(1794564000+45, 0))

	h.poll()

	assert.Equal(t, int64(45), h.serverGauge(t, serverStatusAgeMetric))
	assert.Equal(t, int64(1), h.serverGauge(t, serverUpMetric))
}

func TestServerMetricsFileOlderThanStaleAfterIsDownButStillReportsItsContent(t *testing.T) {
	h := newMetricsHarness(t)
	h.writeFixture(t, "v1-two-clients.txt")
	h.setClock(localTime(t, "2026-11-13 10:02:01"))

	h.poll()

	assert.Equal(t, int64(0), h.serverGauge(t, serverUpMetric))
	assert.Equal(t, int64(121), h.serverGauge(t, serverStatusAgeMetric))
	assert.Equal(t, int64(2), h.serverGauge(t, serverClientsMetric))
	assert.Len(t, sumPoints(t, h.metric(t, bytesReceivedMetric)), 2, "the client series stay as they were")
}

func TestServerMetricsAgeEqualToStaleAfterIsStillFresh(t *testing.T) {
	h := newMetricsHarness(t)
	h.writeFixture(t, "v1-two-clients.txt")
	h.setClock(localTime(t, "2026-11-13 10:02:00"))

	h.poll()

	assert.Equal(t, int64(1), h.serverGauge(t, serverUpMetric))
}

func TestServerMetricsStaleAfterOptionMovesTheLimit(t *testing.T) {
	h := newMetricsHarness(t)
	h.recv.config.StaleAfter = 10 * time.Second
	h.writeFixture(t, "v1-two-clients.txt")

	h.poll()

	assert.Equal(t, int64(0), h.serverGauge(t, serverUpMetric), "30 s is older than 10 s")
}

func TestServerMetricsAFileWithNoClientStillGivesTheThreeServerMetrics(t *testing.T) {
	h := newMetricsHarness(t)
	h.writeFixture(t, "v1-zero-clients.txt")
	h.setClock(localTime(t, "2026-11-13 10:01:10"))

	h.poll()

	require.Len(t, h.sink.AllMetrics(), 1)
	assert.ElementsMatch(t, []string{serverUpMetric, serverClientsMetric, serverStatusAgeMetric}, metricNames(h.last(t)))
	assert.Equal(t, int64(1), h.serverGauge(t, serverUpMetric))
	assert.Equal(t, int64(0), h.serverGauge(t, serverClientsMetric))
	assert.Equal(t, int64(10), h.serverGauge(t, serverStatusAgeMetric))
}

func TestServerMetricsClientsCountsSessionsNotMergedSeries(t *testing.T) {
	h := newMetricsHarness(t)
	h.writeFixture(t, "v1-same-ip.txt")

	h.poll()

	assert.Equal(t, int64(3), h.serverGauge(t, serverClientsMetric), "two sessions of one name from one IP, and one more client")
	assert.Len(t, sumPoints(t, h.metric(t, bytesReceivedMetric)), 2, "the series are merged as before")
}

func TestServerMetricsRepeatEveryPollWhileTheClientSeriesWaitForANewSnapshot(t *testing.T) {
	h := newMetricsHarness(t)
	h.writeFixture(t, "v1-two-clients.txt")
	h.poll()

	h.setClock(localTime(t, "2026-11-13 10:00:50"))
	h.poll()

	require.Len(t, h.sink.AllMetrics(), 2)
	assert.False(t, hasClientSeries(h.last(t)), "an unchanged snapshot sends no client series")
	assert.Equal(t, int64(50), h.serverGauge(t, serverStatusAgeMetric))
	assert.Equal(t, 1, h.clientBatches())
}

func TestServerMetricsMissingFileIsDownWithNothingElse(t *testing.T) {
	h := newMetricsHarness(t)

	h.poll()

	require.Len(t, h.sink.AllMetrics(), 1)
	assert.Equal(t, []string{serverUpMetric}, metricNames(h.last(t)))
	assert.Equal(t, int64(0), h.serverGauge(t, serverUpMetric))
}

func TestServerMetricsMissingFileWarnsOnceAndReportsDownEveryPoll(t *testing.T) {
	h := newMetricsHarness(t)

	h.poll()
	h.poll()
	h.poll()

	assert.Len(t, h.sink.AllMetrics(), 3)
	assert.Equal(t, 1, h.logs.FilterLevelExact(zapcore.WarnLevel).Len())
}

func TestServerMetricsUnreadablePathIsDownWithNoClientSeries(t *testing.T) {
	h := newMetricsHarness(t)
	h.recv.config.Path = t.TempDir() // a directory cannot be read as a file

	h.poll()

	assert.Equal(t, []string{serverUpMetric}, metricNames(h.last(t)))
	assert.Equal(t, int64(0), h.serverGauge(t, serverUpMetric))
}

func TestServerMetricsFileThatIsNotAStatusFileIsDown(t *testing.T) {
	h := newMetricsHarness(t)
	h.writeFixture(t, "unknown-shape.txt")

	h.poll()

	assert.Equal(t, []string{serverUpMetric}, metricNames(h.last(t)))
	assert.Equal(t, int64(0), h.serverGauge(t, serverUpMetric))
}

func TestServerMetricsAFileBackAfterAMissingOneIsUpAgain(t *testing.T) {
	h := newMetricsHarness(t)
	h.poll()
	assert.Equal(t, int64(0), h.serverGauge(t, serverUpMetric))

	h.writeFixture(t, "v1-two-clients.txt")
	h.poll()

	assert.Equal(t, int64(1), h.serverGauge(t, serverUpMetric))
	assert.True(t, hasClientSeries(h.last(t)))
}

func TestServerMetricsAHalfWrittenSnapshotIsNotReportedEitherWay(t *testing.T) {
	h := newMetricsHarness(t)
	h.writeFixture(t, "v1-partial.txt")

	h.poll()

	assert.Empty(t, h.sink.AllMetrics(), "the file is rewritten in place; the next poll reads it whole")
}

func TestServerMetricsShapeIsAGaugeWithAUnitAndADescription(t *testing.T) {
	h := newMetricsHarness(t)
	h.writeFixture(t, "v1-two-clients.txt")

	h.poll()

	for name, unit := range map[string]string{serverUpMetric: "1", serverClientsMetric: "{client}", serverStatusAgeMetric: "s"} {
		m := h.metric(t, name)
		assert.Equal(t, pmetric.MetricTypeGauge, m.Type(), name)
		assert.Equal(t, unit, m.Unit(), name)
		assert.NotEmpty(t, m.Description(), name)
		assert.True(t, strings.HasPrefix(name, "openvpn.server."), name)
	}
	scope := h.last(t).ResourceMetrics().At(0).ScopeMetrics().At(0).Scope()
	assert.Equal(t, scopeName, scope.Name())
}

func TestServerMetricsPointsCarryTheTimeOfTheClockAndNoAttributes(t *testing.T) {
	h := newMetricsHarness(t)
	h.writeFixture(t, "v1-two-clients.txt")

	h.poll()

	dp := h.metric(t, serverUpMetric).Gauge().DataPoints().At(0)
	assert.True(t, localTime(t, "2026-11-13 10:00:30").Equal(dp.Timestamp().AsTime()))
	assert.Zero(t, dp.Attributes().Len())
}

func TestServerMetricsLogsOnlyReceiverEmitsNoMetrics(t *testing.T) {
	h := newHarness(t, false)
	h.writeFixture(t, "v1-two-clients.txt")

	h.poll()

	assert.Nil(t, h.recv.metrics)
	assert.Len(t, h.records(), 2)
}

func TestServerMetricsClientSeriesStayTheSameAsBefore(t *testing.T) {
	h := newMetricsHarness(t)
	h.writeFixture(t, "v1-two-clients.txt")

	h.poll()

	ms := h.last(t).ResourceMetrics().At(0).ScopeMetrics().At(0).Metrics()
	var client []string
	for i := range ms.Len() {
		if strings.HasPrefix(ms.At(i).Name(), "openvpn.client.") {
			client = append(client, ms.At(i).Name())
		}
	}
	assert.Equal(t, []string{bytesReceivedMetric, bytesSentMetric, connectedSinceMetric}, client)
	assert.Equal(t, 6, h.clientPoints())
}

func TestStaleAfterDefaultsToTwoMinutes(t *testing.T) {
	cfg := createDefaultConfig().(*Config)

	assert.Equal(t, 120*time.Second, cfg.StaleAfter)
	assert.Equal(t, 120*time.Second, defaultStaleAfter)
}

func TestValidateRejectsAStaleAfterOfZeroOrLess(t *testing.T) {
	for _, limit := range []time.Duration{0, -time.Second} {
		cfg := &Config{Path: "/p", PollInterval: time.Second, StaleAfter: limit, Output: outputMetrics}

		assert.ErrorContains(t, cfg.Validate(), "stale_after must be positive", limit.String())
	}
}

func TestStaleAfterIsTheOptionNamedStaleAfter(t *testing.T) {
	field, ok := reflect.TypeOf(Config{}).FieldByName("StaleAfter")

	require.True(t, ok)
	assert.Equal(t, "stale_after", field.Tag.Get("mapstructure"))
	assert.Equal(t, reflect.TypeOf(time.Duration(0)), field.Type)
}
