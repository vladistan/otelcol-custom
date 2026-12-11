// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package macmempressurereceiver

import (
	"context"
	"errors"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/receiver/receivertest"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

// fakeSysctl returns scripted values and errors by sysctl name.
type fakeSysctl struct {
	values map[string]uint32
	errs   map[string]error
}

func (f *fakeSysctl) read(name string) (uint32, error) {
	if err := f.errs[name]; err != nil {
		return 0, err
	}
	return f.values[name], nil
}

func newTestReceiver(t *testing.T, f *fakeSysctl) (*memReceiver, *observer.ObservedLogs) {
	t.Helper()
	core, logs := observer.New(zapcore.DebugLevel)
	settings := receivertest.NewNopSettings(NewFactory().Type())
	settings.Logger = zap.New(core)
	return newReceiver(settings, NewFactory().CreateDefaultConfig().(*Config), consumertest.NewNop(), f.read), logs
}

func metricByName(t *testing.T, md pmetric.Metrics, name string) (pmetric.Metric, bool) {
	t.Helper()
	if md.ResourceMetrics().Len() == 0 {
		return pmetric.Metric{}, false
	}
	sms := md.ResourceMetrics().At(0).ScopeMetrics()
	require.Equal(t, 1, sms.Len())
	assert.Equal(t, scopeName, sms.At(0).Scope().Name())
	ms := sms.At(0).Metrics()
	for i := 0; i < ms.Len(); i++ {
		if ms.At(i).Name() == name {
			return ms.At(i), true
		}
	}
	return pmetric.Metric{}, false
}

func warnCount(logs *observer.ObservedLogs) int {
	return logs.FilterLevelExact(zapcore.WarnLevel).Len()
}

func TestScrapeLevel(t *testing.T) {
	for _, tc := range []struct {
		raw   uint32
		state string
	}{
		{1, "normal"},
		{2, "warning"},
		{4, "critical"},
	} {
		t.Run(tc.state, func(t *testing.T) {
			r, logs := newTestReceiver(t, &fakeSysctl{values: map[string]uint32{sysctlLevel: tc.raw, sysctlPercent: 40}})
			md := r.scrape(time.Unix(1700000000, 0))
			m, ok := metricByName(t, md, metricLevel)
			require.True(t, ok)
			assert.Equal(t, "1", m.Unit())
			require.Equal(t, 1, m.Gauge().DataPoints().Len())
			dp := m.Gauge().DataPoints().At(0)
			assert.Equal(t, int64(tc.raw), dp.IntValue())
			state, _ := dp.Attributes().Get("state")
			assert.Equal(t, tc.state, state.Str())
			assert.Zero(t, warnCount(logs))
		})
	}
}

func TestScrapeUnknownLevelKeepsTheRawValueWithStateUnknown(t *testing.T) {
	for _, raw := range []uint32{0, 3, 8} {
		f := &fakeSysctl{values: map[string]uint32{sysctlLevel: raw, sysctlPercent: 55}}
		r, logs := newTestReceiver(t, f)
		for range 3 {
			md := r.scrape(time.Now())
			m, ok := metricByName(t, md, metricLevel)
			require.True(t, ok, "level %d", raw)
			require.Equal(t, 1, m.Gauge().DataPoints().Len())
			dp := m.Gauge().DataPoints().At(0)
			assert.Equal(t, int64(raw), dp.IntValue())
			state, _ := dp.Attributes().Get("state")
			assert.Equal(t, "unknown", state.Str())
			_, ok = metricByName(t, md, metricPercent)
			assert.True(t, ok, "percent still emitted")
		}
		assert.Zero(t, warnCount(logs), "level %d", raw)
	}
}

func TestScrapeReadErrorEmitsNoPointAndWarnsOnce(t *testing.T) {
	for _, tc := range []struct{ failing, failedMetric, otherMetric string }{
		{sysctlLevel, metricLevel, metricPercent},
		{sysctlPercent, metricPercent, metricLevel},
	} {
		t.Run(tc.failing, func(t *testing.T) {
			f := &fakeSysctl{
				values: map[string]uint32{sysctlLevel: 1, sysctlPercent: 70},
				errs:   map[string]error{tc.failing: errors.New("boom")},
			}
			r, logs := newTestReceiver(t, f)
			for range 3 {
				md := r.scrape(time.Now())
				_, ok := metricByName(t, md, tc.failedMetric)
				assert.False(t, ok)
				_, ok = metricByName(t, md, tc.otherMetric)
				assert.True(t, ok, "the other metric is still emitted")
			}
			assert.Equal(t, 1, warnCount(logs), "no repeat on consecutive failures")

			delete(f.errs, tc.failing)
			md := r.scrape(time.Now())
			assert.Equal(t, 2, md.MetricCount(), "recovery emits both metrics")
			assert.Equal(t, 1, warnCount(logs))

			f.errs[tc.failing] = errors.New("boom again")
			r.scrape(time.Now())
			assert.Equal(t, 2, warnCount(logs), "a failure after recovery warns again")
		})
	}
}

func TestScrapePercentPassesThrough(t *testing.T) {
	for _, pct := range []uint32{0, 1, 42, 100} {
		r, _ := newTestReceiver(t, &fakeSysctl{values: map[string]uint32{sysctlLevel: 1, sysctlPercent: pct}})
		m, ok := metricByName(t, r.scrape(time.Now()), metricPercent)
		require.True(t, ok)
		assert.Equal(t, "%", m.Unit())
		assert.Equal(t, int64(pct), m.Gauge().DataPoints().At(0).IntValue())
	}
}

func TestScrapeBothFailEmitsNothing(t *testing.T) {
	f := &fakeSysctl{errs: map[string]error{sysctlLevel: errors.New("x"), sysctlPercent: errors.New("y")}}
	r, logs := newTestReceiver(t, f)
	md := r.scrape(time.Now())
	assert.Zero(t, md.DataPointCount())
	assert.Equal(t, 2, warnCount(logs))
}

func TestStartShutdownDelivers(t *testing.T) {
	sink := new(consumertest.MetricsSink)
	f := &fakeSysctl{values: map[string]uint32{sysctlLevel: 2, sysctlPercent: 30}}
	settings := receivertest.NewNopSettings(NewFactory().Type())
	r := newReceiver(settings, NewFactory().CreateDefaultConfig().(*Config), sink, f.read)
	require.NoError(t, r.Start(context.Background(), componenttest.NewNopHost()))
	require.Eventually(t, func() bool { return sink.DataPointCount() >= 2 }, 5*time.Second, 10*time.Millisecond)
	require.NoError(t, r.Shutdown(context.Background()))
}

func TestSysctlStubOffDarwin(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("the real reader runs on this OS")
	}
	_, err := readSysctl(sysctlLevel)
	assert.ErrorContains(t, err, "not supported on this platform")
}
