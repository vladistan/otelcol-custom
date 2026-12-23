// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package logrecombineprocessor

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/processor/processortest"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

// outRow is one output record: its text, its severity number and its container.
type outRow struct {
	container, message string
	severity           plog.SeverityNumber
}

// rejectingSink rejects the first calls that fit reject, then accepts. A nil reject rejects none.
type rejectingSink struct {
	mu     sync.Mutex
	reject func(ctx context.Context, call int) bool
	// rejectContainer rejects every batch whose first resource is of this container.
	rejectContainer string
	calls           int
	rows            []outRow
}

func (*rejectingSink) Capabilities() consumer.Capabilities { return consumer.Capabilities{} }

func (s *rejectingSink) ConsumeLogs(ctx context.Context, ld plog.Logs) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	if s.reject != nil && s.reject(ctx, s.calls) {
		return errors.New("sink rejects the batch")
	}
	if s.rejectContainer != "" && ld.ResourceLogs().Len() > 0 {
		if name, _ := ld.ResourceLogs().At(0).Resource().Attributes().Get("container.name"); name.Str() == s.rejectContainer {
			return errors.New("sink rejects the container")
		}
	}
	for i := 0; i < ld.ResourceLogs().Len(); i++ {
		rl := ld.ResourceLogs().At(i)
		name, _ := rl.Resource().Attributes().Get("container.name")
		for j := 0; j < rl.ScopeLogs().Len(); j++ {
			lrs := rl.ScopeLogs().At(j).LogRecords()
			for k := 0; k < lrs.Len(); k++ {
				msg, _ := lrs.At(k).Body().Map().Get("MESSAGE")
				s.rows = append(s.rows, outRow{container: name.Str(), message: msg.Str(), severity: lrs.At(k).SeverityNumber()})
			}
		}
	}
	return nil
}

func (s *rejectingSink) output() []outRow {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]outRow(nil), s.rows...)
}

func (s *rejectingSink) callCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

// rejectFirst rejects the first n calls.
func rejectFirst(n int) func(context.Context, int) bool {
	return func(_ context.Context, call int) bool { return call <= n }
}

type legacyHarness struct {
	p      *logsProcessor
	sink   *rejectingSink
	reader *sdkmetric.ManualReader
}

func newLegacyHarness(t *testing.T, sink *rejectingSink, mutate func(*Config)) *legacyHarness {
	t.Helper()
	cfg := createDefaultConfig().(*Config)
	cfg.IsFirstEntryPattern = `^\d{4}-\d\d-\d\dT`
	slowTimers(cfg)
	if mutate != nil {
		mutate(cfg)
	}
	require.NoError(t, cfg.Validate())
	reader := sdkmetric.NewManualReader()
	set := processortest.NewNopSettings(component.MustNewType(typeStr))
	set.MeterProvider = sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	p, err := newLogsProcessor(set, cfg, sink)
	require.NoError(t, err)
	require.NoError(t, p.Start(context.Background(), nil))
	t.Cleanup(func() { assert.NoError(t, p.Shutdown(context.Background())) })
	return &legacyHarness{p: p, sink: sink, reader: reader}
}

func (h *legacyHarness) counter(name string) int64 {
	var rm metricdata.ResourceMetrics
	if err := h.reader.Collect(context.Background(), &rm); err != nil {
		return -1
	}
	var total int64
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if m.Name != name {
				continue
			}
			for _, dp := range m.Data.(metricdata.Sum[int64]).DataPoints {
				total += dp.Value
			}
		}
	}
	return total
}

func (h *legacyHarness) send(t *testing.T, ctx context.Context, container string, sev plog.SeverityNumber, lines ...string) {
	t.Helper()
	for _, line := range lines {
		ld := journalLog("c-"+container, container, "900", line)
		ld.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(0).SetSeverityNumber(sev)
		require.NoError(t, h.p.ConsumeLogs(ctx, ld))
	}
}

const (
	headLine  = "2026-12-01T00:00:00 request failed"
	frameLine = `  File "app.py", line 7, in handler`
	codeLine  = "    run()"
	finalLine = "ValueError: bad input"
)

func TestLegacyTrace_ExceptionLineEndsTheRowAndTheNeighbourStaysApart(t *testing.T) {
	h := newLegacyHarness(t, &rejectingSink{}, nil)
	ctx := context.Background()

	h.send(t, ctx, "web", plog.SeverityNumberInfo, headLine, frameLine, codeLine, finalLine, "INFO listening on 0.0.0.0")
	settle(h.p)

	assert.Equal(t, []outRow{
		{"web", strings.Join([]string{headLine, frameLine, codeLine, finalLine}, "\n"), plog.SeverityNumberError},
		{"web", "INFO listening on 0.0.0.0", plog.SeverityNumberInfo},
	}, h.sink.output())
}

func TestLegacyTrace_HeaderLineWithNoTimestampStartsATraceToo(t *testing.T) {
	h := newLegacyHarness(t, &rejectingSink{}, nil)

	h.send(t, context.Background(), "web", plog.SeverityNumberUnspecified,
		"Traceback (most recent call last):", frameLine, finalLine, "next line")
	settle(h.p)

	assert.Equal(t, []outRow{
		{"web", "Traceback (most recent call last):\n" + frameLine + "\n" + finalLine, plog.SeverityNumberError},
		{"web", "next line", plog.SeverityNumberUnspecified},
	}, h.sink.output())
}

func TestLegacyTrace_SeverityOfErrorOrAboveStays(t *testing.T) {
	h := newLegacyHarness(t, &rejectingSink{}, nil)

	h.send(t, context.Background(), "web", plog.SeverityNumberFatal, headLine, frameLine, finalLine)
	settle(h.p)

	rows := h.sink.output()
	require.Len(t, rows, 1)
	assert.Equal(t, plog.SeverityNumberFatal, rows[0].severity)
}

func TestLegacyTrace_LinesWithNoTracebackLineFollowTheOldRules(t *testing.T) {
	h := newLegacyHarness(t, &rejectingSink{}, nil)

	h.send(t, context.Background(), "web", plog.SeverityNumberInfo, headLine, "second", "Note: third")
	settle(h.p)

	assert.Equal(t, []outRow{{"web", headLine + "\nsecond\nNote: third", plog.SeverityNumberInfo}}, h.sink.output())
}

func TestLegacyTrace_FrameRowsAndEmptyRowsJoinTheHeadWithoutText(t *testing.T) {
	h := newLegacyHarness(t, &rejectingSink{}, nil)
	ctx := context.Background()

	h.send(t, ctx, "sentry", plog.SeverityNumberError, headLine, frameLine, codeLine)
	h.send(t, ctx, "sentry", plog.SeverityNumberError, "", "")
	h.send(t, ctx, "sentry", plog.SeverityNumberError, `  File "lib.py", line 3, in inner`, "")
	h.send(t, ctx, "sentry", plog.SeverityNumberError, finalLine)
	settle(h.p)

	assert.Equal(t, []outRow{{"sentry",
		strings.Join([]string{headLine, frameLine, codeLine, `  File "lib.py", line 3, in inner`, finalLine}, "\n"),
		plog.SeverityNumberError}}, h.sink.output())
}

func TestLegacyTrace_ARowOfAnotherContainerAfterTheWindowOrWithNoHeadStaysSeparate(t *testing.T) {
	h := newLegacyHarness(t, &rejectingSink{}, nil)
	ctx := context.Background()

	h.send(t, ctx, "sentry", plog.SeverityNumberError, headLine, frameLine)
	h.send(t, ctx, "other", plog.SeverityNumberError, `  File "x.py", line 1, in other`)
	h.p.flushStale(time.Now().Add(2 * time.Hour))
	h.send(t, ctx, "sentry", plog.SeverityNumberError, `  File "late.py", line 2, in late`)
	settle(h.p)

	assert.ElementsMatch(t, []outRow{
		{"sentry", headLine + "\n" + frameLine, plog.SeverityNumberError},
		{"other", `  File "x.py", line 1, in other`, plog.SeverityNumberError},
		{"sentry", `  File "late.py", line 2, in late`, plog.SeverityNumberError},
	}, h.sink.output())
}

func TestLegacyTrace_SizeLimitDoesNotEndATracebackWhileFramesFollow(t *testing.T) {
	h := newLegacyHarness(t, &rejectingSink{}, func(c *Config) { c.MaxBatchSize = 4 })
	lines := []string{headLine}
	for i := 0; i < 9; i++ {
		lines = append(lines, fmt.Sprintf("  File \"m%d.py\", line %d, in f%d", i, i, i), codeLine)
	}
	lines = append(lines, finalLine)

	h.send(t, context.Background(), "sentry", plog.SeverityNumberError, lines...)
	settle(h.p)

	assert.Equal(t, []outRow{{"sentry", strings.Join(lines, "\n"), plog.SeverityNumberError}}, h.sink.output())
}

func TestFlushRetry_RejectedFirstTimerFlushReachesTheSinkOnALaterTickHeadFirst(t *testing.T) {
	h := newLegacyHarness(t, &rejectingSink{reject: rejectFirst(1)}, nil)

	h.send(t, context.Background(), "web", plog.SeverityNumberInfo, headLine, "second")
	h.p.flushStale(time.Now().Add(2 * time.Hour))

	require.Eventually(t, func() bool { return len(h.sink.output()) == 1 }, 2*time.Second, 5*time.Millisecond)
	assert.Equal(t, []outRow{{"web", headLine + "\nsecond", plog.SeverityNumberInfo}}, h.sink.output())
	assert.Equal(t, int64(1), h.counter("otelcol_logrecombine_flush_failed"))
	assert.Equal(t, int64(0), h.counter("otelcol_logrecombine_flush_dropped"))
}

func TestFlushRetry_FourRejectionsDropTheBatchAndCountIt(t *testing.T) {
	h := newLegacyHarness(t, &rejectingSink{reject: rejectFirst(4)}, nil)

	h.send(t, context.Background(), "web", plog.SeverityNumberInfo, headLine, "second")
	h.p.flushStale(time.Now().Add(2 * time.Hour))

	require.Eventually(t, func() bool { return h.counter("otelcol_logrecombine_flush_dropped") == 1 }, 2*time.Second, 5*time.Millisecond)
	time.Sleep(30 * time.Millisecond)
	assert.Empty(t, h.sink.output())
	assert.Equal(t, 4, h.sink.callCount())
	assert.Equal(t, int64(4), h.counter("otelcol_logrecombine_flush_failed"))
}

func TestFlushRetry_ADroppedBatchDoesNotBlockTheOnesBehindIt(t *testing.T) {
	h := newLegacyHarness(t, &rejectingSink{rejectContainer: "first"}, nil)
	ctx := context.Background()

	h.send(t, ctx, "first", plog.SeverityNumberInfo, headLine)
	h.p.flushStale(time.Now().Add(2 * time.Hour))
	h.send(t, ctx, "second", plog.SeverityNumberInfo, headLine)
	h.p.flushStale(time.Now().Add(4 * time.Hour))

	require.Eventually(t, func() bool { return len(h.sink.output()) == 1 }, 2*time.Second, 5*time.Millisecond)
	assert.Equal(t, "second", h.sink.output()[0].container)
	require.Eventually(t, func() bool { return h.counter("otelcol_logrecombine_flush_dropped") == 1 }, 2*time.Second, 5*time.Millisecond)
}

type ctxKey struct{}

// TestFlushRetry_BoundaryLegacyPathKeepsEveryLineOnceAndInOrder sends 119 lines with no timestamp
// within about 100 ms for one source, with max_timeout 80 ms and max_batch_size 50. The sink rejects
// the first timer flush and then accepts.
func TestFlushRetry_BoundaryLegacyPathKeepsEveryLineOnceAndInOrder(t *testing.T) {
	sink := &rejectingSink{}
	var once sync.Once
	sink.reject = func(ctx context.Context, _ int) bool {
		if ctx.Value(ctxKey{}) != nil {
			return false
		}
		rejected := false
		once.Do(func() { rejected = true })
		return rejected
	}
	h := newLegacyHarness(t, sink, func(c *Config) {
		c.GapTimeout = 30 * time.Millisecond
		c.MaxTimeout = 80 * time.Millisecond
		c.MaxBatchSize = 50
	})
	ctx := context.WithValue(context.Background(), ctxKey{}, true)
	want := make([]string, 0, 119)
	for i := 0; i < 119; i++ {
		want = append(want, fmt.Sprintf("line %03d", i))
	}

	for _, line := range want {
		h.send(t, ctx, "web", plog.SeverityNumberInfo, line)
		time.Sleep(800 * time.Microsecond)
	}

	require.Eventually(t, func() bool {
		n := 0
		for _, r := range sink.output() {
			n += strings.Count(r.message, "\n") + 1
		}
		return n == len(want)
	}, 3*time.Second, 5*time.Millisecond)
	var got []string
	for _, r := range sink.output() {
		got = append(got, strings.Split(r.message, "\n")...)
	}
	assert.Equal(t, want, got)
	assert.GreaterOrEqual(t, h.counter("otelcol_logrecombine_flush_failed"), int64(1))
	assert.Equal(t, int64(0), h.counter("otelcol_logrecombine_flush_dropped"))
}

func TestLegacyFlush_GapTimeoutFlushesTheBuffer(t *testing.T) {
	h := newLegacyHarness(t, &rejectingSink{}, func(c *Config) { c.GapTimeout = 20 * time.Millisecond })

	h.send(t, context.Background(), "web", plog.SeverityNumberInfo, headLine, "second")

	require.Eventually(t, func() bool { return len(h.sink.output()) == 1 }, 2*time.Second, 5*time.Millisecond)
	assert.Equal(t, headLine+"\nsecond", h.sink.output()[0].message)
}

func TestLegacyFlush_MaxTimeoutFlushesABufferThatKeepsGrowing(t *testing.T) {
	h := newLegacyHarness(t, &rejectingSink{}, func(c *Config) {
		c.GapTimeout = time.Second
		c.MaxTimeout = 40 * time.Millisecond
	})
	ctx := context.Background()

	h.send(t, ctx, "web", plog.SeverityNumberInfo, headLine)
	for i := 0; i < 8; i++ {
		time.Sleep(10 * time.Millisecond)
		h.send(t, ctx, "web", plog.SeverityNumberInfo, fmt.Sprintf("more %d", i))
	}

	require.Eventually(t, func() bool { return len(h.sink.output()) >= 1 }, 2*time.Second, 5*time.Millisecond)
	assert.True(t, strings.HasPrefix(h.sink.output()[0].message, headLine))
}
