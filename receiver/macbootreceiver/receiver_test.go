// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package macbootreceiver

import (
	"context"
	"errors"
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

var testBoot = time.Date(2024, 5, 6, 7, 8, 9, 0, time.UTC)

// fakeSource returns scripted values. When block is set, both reads wait for
// it to close or for the context to end.
type fakeSource struct {
	boot     time.Time
	bootErr  error
	cause    int
	causeErr error
	block    chan struct{}
}

func (f *fakeSource) wait(ctx context.Context) error {
	if f.block == nil {
		return nil
	}
	select {
	case <-f.block:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (f *fakeSource) BootTime(ctx context.Context) (time.Time, error) {
	if err := f.wait(ctx); err != nil {
		return time.Time{}, err
	}
	return f.boot, f.bootErr
}

func (f *fakeSource) ShutdownCause(ctx context.Context) (int, error) {
	if err := f.wait(ctx); err != nil {
		return 0, err
	}
	return f.cause, f.causeErr
}

type harness struct {
	r        *bootReceiver
	logs     *consumertest.LogsSink
	metrics  *consumertest.MetricsSink
	observed *observer.ObservedLogs
}

func newHarness(t *testing.T, src bootSource, withMetrics, withLogs bool) *harness {
	t.Helper()
	core, observed := observer.New(zapcore.DebugLevel)
	set := receivertest.NewNopSettings(NewFactory().Type())
	set.Logger = zap.New(core)
	h := &harness{
		r:        newReceiver(set, NewFactory().CreateDefaultConfig().(*Config), src),
		logs:     new(consumertest.LogsSink),
		metrics:  new(consumertest.MetricsSink),
		observed: observed,
	}
	if withMetrics {
		h.r.setMetrics(h.metrics)
	}
	if withLogs {
		h.r.setLogs(h.logs)
	}
	return h
}

func (h *harness) start(t *testing.T) {
	t.Helper()
	require.NoError(t, h.r.Start(context.Background(), componenttest.NewNopHost()))
	t.Cleanup(func() { _ = h.r.Shutdown(context.Background()) })
}

func (h *harness) warns() int { return h.observed.FilterLevelExact(zapcore.WarnLevel).Len() }

func okSource() *fakeSource { return &fakeSource{boot: testBoot, cause: 5} }

func TestEmitsOnceAtStart(t *testing.T) {
	h := newHarness(t, okSource(), true, true)
	h.start(t)
	require.Eventually(t, func() bool { return h.logs.LogRecordCount() == 1 && h.metrics.DataPointCount() == 1 },
		2*time.Second, 5*time.Millisecond)
	time.Sleep(300 * time.Millisecond)
	assert.Equal(t, 1, h.logs.LogRecordCount())
	assert.Equal(t, 1, h.metrics.DataPointCount())

	rec := h.logs.AllLogs()[0].ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(0)
	assert.Equal(t, "macOS booted at 2024-05-06T07:08:09Z, previous shutdown cause 5", rec.Body().Str())
	assert.Equal(t, "INFO", rec.SeverityText())
	attrs := rec.Attributes().AsRaw()
	assert.Equal(t, map[string]any{
		"log.source":                "macos.boot",
		"macos.boot.time":           "2024-05-06T07:08:09Z",
		"macos.boot.shutdown_cause": int64(5),
	}, attrs)

	m := h.metrics.AllMetrics()[0].ResourceMetrics().At(0).ScopeMetrics().At(0).Metrics().At(0)
	assert.Equal(t, "system.boot.time", m.Name())
	assert.Equal(t, "s", m.Unit())
	require.Equal(t, pmetric.MetricTypeGauge, m.Type())
	dp := m.Gauge().DataPoints().At(0)
	assert.Equal(t, float64(testBoot.Unix()), dp.DoubleValue())
	assert.Equal(t, 0, dp.Attributes().Len())
}

func TestRestartEmitsAgain(t *testing.T) {
	old := newSource
	newSource = func() bootSource { return okSource() }
	t.Cleanup(func() { newSource = old })

	f := NewFactory()
	cfg := f.CreateDefaultConfig()
	set := receivertest.NewNopSettings(f.Type())
	for i := 0; i < 2; i++ {
		sink := new(consumertest.LogsSink)
		r, err := f.CreateLogs(context.Background(), set, cfg, sink)
		require.NoError(t, err)
		require.NoError(t, r.Start(context.Background(), componenttest.NewNopHost()))
		require.Eventually(t, func() bool { return sink.LogRecordCount() == 1 }, 2*time.Second, 5*time.Millisecond)
		require.NoError(t, r.Shutdown(context.Background()))
	}
}

func TestBootTimeFails(t *testing.T) {
	src := okSource()
	src.bootErr = errors.New("boom")
	h := newHarness(t, src, true, true)
	h.start(t)
	require.Eventually(t, func() bool { return h.logs.LogRecordCount() == 1 }, 2*time.Second, 5*time.Millisecond)
	assert.Equal(t, 0, h.metrics.DataPointCount())
	assert.Equal(t, 1, h.warns())
	rec := h.logs.AllLogs()[0].ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(0)
	_, hasTime := rec.Attributes().Get("macos.boot.time")
	assert.False(t, hasTime)
}

func TestCauseFails(t *testing.T) {
	src := okSource()
	src.causeErr = errors.New("boom")
	h := newHarness(t, src, true, true)
	h.start(t)
	require.Eventually(t, func() bool { return h.logs.LogRecordCount() == 1 && h.metrics.DataPointCount() == 1 },
		2*time.Second, 5*time.Millisecond)
	rec := h.logs.AllLogs()[0].ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(0)
	_, hasCause := rec.Attributes().Get("macos.boot.shutdown_cause")
	assert.False(t, hasCause)
	assert.Equal(t, "macOS booted at 2024-05-06T07:08:09Z", rec.Body().Str())
	assert.Equal(t, 1, h.warns())
}

func TestBothFail(t *testing.T) {
	h := newHarness(t, &fakeSource{bootErr: errors.New("a"), causeErr: errors.New("b")}, true, true)
	h.start(t)
	require.Eventually(t, func() bool { return h.warns() == 2 }, 2*time.Second, 5*time.Millisecond)
	require.NoError(t, h.r.Shutdown(context.Background()))
	assert.Equal(t, 0, h.logs.LogRecordCount())
	assert.Equal(t, 0, h.metrics.DataPointCount())
}

func TestOnlyOnePipeline(t *testing.T) {
	hm := newHarness(t, okSource(), true, false)
	hm.start(t)
	require.Eventually(t, func() bool { return hm.metrics.DataPointCount() == 1 }, 2*time.Second, 5*time.Millisecond)
	assert.Equal(t, 0, hm.logs.LogRecordCount())

	hl := newHarness(t, okSource(), false, true)
	hl.start(t)
	require.Eventually(t, func() bool { return hl.logs.LogRecordCount() == 1 }, 2*time.Second, 5*time.Millisecond)
	assert.Equal(t, 0, hl.metrics.DataPointCount())
}

func TestSharedStartRunsOnce(t *testing.T) {
	h := newHarness(t, okSource(), true, true)
	host := componenttest.NewNopHost()
	require.NoError(t, h.r.Start(context.Background(), host))
	require.NoError(t, h.r.Start(context.Background(), host))
	require.Eventually(t, func() bool { return h.logs.LogRecordCount() >= 1 }, 2*time.Second, 5*time.Millisecond)
	time.Sleep(100 * time.Millisecond)
	assert.Equal(t, 1, h.logs.LogRecordCount())
	require.NoError(t, h.r.Shutdown(context.Background()))
	require.NoError(t, h.r.Shutdown(context.Background()))
}

func TestStartReturnsBeforeSlowSource(t *testing.T) {
	src := okSource()
	src.block = make(chan struct{})
	h := newHarness(t, src, true, true)
	done := make(chan struct{})
	go func() {
		_ = h.r.Start(context.Background(), componenttest.NewNopHost())
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Start did not return while the source was blocked")
	}
	assert.Equal(t, 0, h.logs.LogRecordCount())
	close(src.block)
	require.Eventually(t, func() bool { return h.logs.LogRecordCount() == 1 }, 2*time.Second, 5*time.Millisecond)
	require.NoError(t, h.r.Shutdown(context.Background()))
}

func TestShutdownCancelsSlowSource(t *testing.T) {
	src := okSource()
	src.block = make(chan struct{})
	h := newHarness(t, src, true, true)
	require.NoError(t, h.r.Start(context.Background(), componenttest.NewNopHost()))
	require.NoError(t, h.r.Shutdown(context.Background()))
	assert.Equal(t, 0, h.logs.LogRecordCount())
}
