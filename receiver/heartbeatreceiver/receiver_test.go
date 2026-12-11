// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package heartbeatreceiver

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/receiver/receivertest"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

// fakeTicker is a ticker the test drives by hand.
type fakeTicker struct {
	c       chan time.Time
	stopped bool
	mu      sync.Mutex
}

func newFakeTicker() *fakeTicker { return &fakeTicker{c: make(chan time.Time)} }

func (f *fakeTicker) C() <-chan time.Time { return f.c }
func (f *fakeTicker) Stop() {
	f.mu.Lock()
	f.stopped = true
	f.mu.Unlock()
}

// fakeClock returns a time the test sets.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) set(t time.Time) {
	c.mu.Lock()
	c.t = t
	c.mu.Unlock()
}

type harness struct {
	r      *heartbeatReceiver
	sink   *consumertest.MetricsSink
	ticker *fakeTicker
	clock  *fakeClock
	logs   *observer.ObservedLogs
}

func newHarness(t *testing.T, next func(*consumertest.MetricsSink) consumer.Metrics) *harness {
	t.Helper()
	core, logs := observer.New(zapcore.DebugLevel)
	settings := receivertest.NewNopSettings(NewFactory().Type())
	settings.Logger = zap.New(core)
	h := &harness{
		sink:   new(consumertest.MetricsSink),
		ticker: newFakeTicker(),
		clock:  &fakeClock{t: time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)},
		logs:   logs,
	}
	var c consumer.Metrics = h.sink
	if next != nil {
		c = next(h.sink)
	}
	h.r = newReceiver(settings, NewFactory().CreateDefaultConfig().(*Config), c, h.clock.now,
		func(time.Duration) ticker { return h.ticker })
	return h
}

func (h *harness) waitPoints(t *testing.T, n int) {
	t.Helper()
	require.Eventually(t, func() bool { return h.sink.DataPointCount() >= n }, 5*time.Second, time.Millisecond)
}

func (h *harness) point(i int) pmetric.NumberDataPoint {
	ms := h.sink.AllMetrics()
	return ms[i].ResourceMetrics().At(0).ScopeMetrics().At(0).Metrics().At(0).Gauge().DataPoints().At(0)
}

func startTime(t *testing.T, dp pmetric.NumberDataPoint) string {
	t.Helper()
	v, ok := dp.Attributes().Get("collector.start_time")
	require.True(t, ok, "attribute collector.start_time missing")
	return v.Str()
}

func TestStartEmitsOnePointAtOnce(t *testing.T) {
	h := newHarness(t, nil)
	require.NoError(t, h.r.Start(context.Background(), componenttest.NewNopHost()))
	t.Cleanup(func() { _ = h.r.Shutdown(context.Background()) })
	h.waitPoints(t, 1)

	m := h.sink.AllMetrics()[0].ResourceMetrics().At(0).ScopeMetrics().At(0)
	assert.Equal(t, scopeName, m.Scope().Name())
	metric := m.Metrics().At(0)
	assert.Equal(t, "otelcol.edge.heartbeat", metric.Name())
	assert.Equal(t, "1", metric.Unit())
	dp := h.point(0)
	assert.Equal(t, int64(1), dp.IntValue())
	assert.Equal(t, "2026-12-08T10:00:00Z", startTime(t, dp))
}

func TestTicksGiveOnePointEachWithTheSameStartTime(t *testing.T) {
	h := newHarness(t, nil)
	require.NoError(t, h.r.Start(context.Background(), componenttest.NewNopHost()))
	t.Cleanup(func() { _ = h.r.Shutdown(context.Background()) })
	h.waitPoints(t, 1)

	const n = 3
	for i := 1; i <= n; i++ {
		h.clock.set(h.clock.now().Add(time.Minute))
		h.ticker.c <- h.clock.now()
		h.waitPoints(t, i+1)
	}
	require.Equal(t, n+1, h.sink.DataPointCount())
	first := startTime(t, h.point(0))
	for i := 0; i <= n; i++ {
		assert.Equal(t, first, startTime(t, h.point(i)))
		assert.Equal(t, int64(1), h.point(i).IntValue())
	}
	assert.Equal(t, pcommon.NewTimestampFromTime(h.clock.now()), h.point(n).Timestamp())
}

func TestRestartChangesTheStartTime(t *testing.T) {
	h := newHarness(t, nil)
	require.NoError(t, h.r.Start(context.Background(), componenttest.NewNopHost()))
	h.waitPoints(t, 1)
	require.NoError(t, h.r.Shutdown(context.Background()))
	before := startTime(t, h.point(0))

	h2 := newHarness(t, nil)
	h2.clock.set(h.clock.now().Add(5 * time.Minute))
	require.NoError(t, h2.r.Start(context.Background(), componenttest.NewNopHost()))
	t.Cleanup(func() { _ = h2.r.Shutdown(context.Background()) })
	h2.waitPoints(t, 1)
	assert.NotEqual(t, before, startTime(t, h2.point(0)))
}

func TestFailingConsumerIsLoggedAndTheLoopGoesOn(t *testing.T) {
	var mu sync.Mutex
	calls := 0
	h := newHarness(t, func(sink *consumertest.MetricsSink) consumer.Metrics {
		c, _ := consumer.NewMetrics(func(ctx context.Context, md pmetric.Metrics) error {
			mu.Lock()
			calls++
			n := calls
			mu.Unlock()
			if n == 1 {
				return errors.New("backend down")
			}
			return sink.ConsumeMetrics(ctx, md)
		})
		return c
	})
	require.NoError(t, h.r.Start(context.Background(), componenttest.NewNopHost()))
	t.Cleanup(func() { _ = h.r.Shutdown(context.Background()) })

	require.Eventually(t, func() bool { return h.logs.Len() > 0 }, 5*time.Second, time.Millisecond)
	h.ticker.c <- h.clock.now()
	h.waitPoints(t, 1)
	assert.NotEmpty(t, h.logs.FilterLevelExact(zapcore.ErrorLevel).All())
}

func TestShutdownStopsTheLoop(t *testing.T) {
	h := newHarness(t, nil)
	require.NoError(t, h.r.Start(context.Background(), componenttest.NewNopHost()))
	h.waitPoints(t, 1)
	require.NoError(t, h.r.Shutdown(context.Background()))

	h.ticker.mu.Lock()
	assert.True(t, h.ticker.stopped)
	h.ticker.mu.Unlock()
	select {
	case h.ticker.c <- h.clock.now():
		t.Fatal("the loop still reads ticks after Shutdown")
	case <-time.After(50 * time.Millisecond):
	}
	assert.Equal(t, 1, h.sink.DataPointCount())
}

func TestShutdownWithoutStart(t *testing.T) {
	h := newHarness(t, nil)
	assert.NoError(t, h.r.Shutdown(context.Background()))
}
