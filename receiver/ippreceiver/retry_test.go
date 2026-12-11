// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package ippreceiver

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/receiver/receivertest"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

// arrival is one batch with the time the receiver delivered it.
type arrival struct {
	at    time.Time
	point point
}

// timedSink records the reachable points of every batch with their arrival time.
type timedSink struct {
	mu   sync.Mutex
	list []arrival
}

func (s *timedSink) consume(_ context.Context, md pmetric.Metrics) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range named(pointsOf(md), "printer.ipp.reachable") {
		s.list = append(s.list, arrival{at: time.Now(), point: p})
	}
	return nil
}

func (s *timedSink) of(printer string) []arrival {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []arrival
	for _, a := range s.list {
		if a.point.attrs["hw.name"] == printer {
			out = append(out, a)
		}
	}
	return out
}

func startTimed(t *testing.T, cfg *Config) (*timedSink, time.Time) {
	t.Helper()
	sink := &timedSink{}
	next, err := consumer.NewMetrics(sink.consume)
	require.NoError(t, err)
	r, err := NewFactory().CreateMetrics(context.Background(), receivertest.NewNopSettings(NewFactory().Type()), cfg, next)
	require.NoError(t, err)
	start := time.Now()
	require.NoError(t, r.Start(context.Background(), componenttest.NewNopHost()))
	t.Cleanup(func() { require.NoError(t, r.Shutdown(context.Background())) })
	return sink, start
}

func retryConfig(interval, timeout time.Duration, printers ...Printer) *Config {
	return &Config{CollectionInterval: interval, Timeout: timeout, Printers: printers}
}

func firstArrival(t *testing.T, sink *timedSink, printer string) arrival {
	t.Helper()
	require.Eventually(t, func() bool { return len(sink.of(printer)) >= 1 }, wait, 5*time.Millisecond)
	return sink.of(printer)[0]
}

func TestRetry_OneTimeoutThenAnswerGivesReachableOne(t *testing.T) {
	p := newFakePrinter(t, healthyAttrs()...)
	p.hangNext(1)
	sink, _ := startTimed(t, retryConfig(2*time.Second, 100*time.Millisecond, Printer{Name: "lab-a", Endpoint: p.endpoint()}))

	first := firstArrival(t, sink, "lab-a")

	assert.Equal(t, 1.0, first.point.value)
	ops, _ := p.recorded()
	assert.Len(t, ops, 2, "the first request timed out and one retry answered")
}

func TestRetry_TwoTimeoutsGiveReachableZeroAfterExactlyTwoRequests(t *testing.T) {
	p := newFakePrinter(t, healthyAttrs()...)
	p.hangNext(2)
	sink, _ := startTimed(t, retryConfig(2*time.Second, 100*time.Millisecond, Printer{Name: "lab-a", Endpoint: p.endpoint()}))

	first := firstArrival(t, sink, "lab-a")

	assert.Equal(t, 0.0, first.point.value)
	ops, _ := p.recorded()
	assert.Len(t, ops, 2, "one retry, not more")
}

func TestRetry_AnErrorThatIsNotATimeoutIsNotRetried(t *testing.T) {
	p := newFakePrinter(t, healthyAttrs()...)
	p.set(0x0400, 0)
	sink, _ := startTimed(t, retryConfig(2*time.Second, 100*time.Millisecond, Printer{Name: "lab-a", Endpoint: p.endpoint()}))

	first := firstArrival(t, sink, "lab-a")

	assert.Equal(t, 0.0, first.point.value)
	ops, _ := p.recorded()
	assert.Len(t, ops, 1)
}

// The timeout is 300 ms and the interval 400 ms: the retry gets the 100 ms that are left, so the
// poll ends inside the interval.
func TestRetry_TheRetryEndsInsideThePollInterval(t *testing.T) {
	const interval = 400 * time.Millisecond
	p := newFakePrinter(t, healthyAttrs()...)
	p.hangNext(2)
	sink, start := startTimed(t, retryConfig(interval, 300*time.Millisecond, Printer{Name: "lab-a", Endpoint: p.endpoint()}))

	first := firstArrival(t, sink, "lab-a")

	assert.Equal(t, 0.0, first.point.value)
	assert.Less(t, first.at.Sub(start), interval+150*time.Millisecond)
}

func TestRetry_ASecondPrintersPollStartsOnTime(t *testing.T) {
	const interval = 300 * time.Millisecond
	sleeper := newFakePrinter(t, healthyAttrs()...)
	sleeper.hangNext(2)
	fast := newFakePrinter(t, healthyAttrs()...)
	sink, start := startTimed(t, retryConfig(interval, 120*time.Millisecond,
		Printer{Name: "sleeper", Endpoint: sleeper.endpoint()},
		Printer{Name: "fast", Endpoint: fast.endpoint()},
	))

	require.Eventually(t, func() bool { return len(sink.of("fast")) >= 2 && len(sink.of("sleeper")) >= 1 }, wait, 5*time.Millisecond)

	a := sink.of("fast")
	assert.Less(t, a[0].at.Sub(start), 100*time.Millisecond, "the first poll of the second printer is not held up by the retry")
	assert.Less(t, a[1].at.Sub(start), interval+150*time.Millisecond, "its second poll comes at the interval")
	assert.Equal(t, 1.0, a[0].point.value)
}

// startCounted runs the receiver with its own telemetry read by the returned reader.
func startCounted(t *testing.T, cfg *Config) (*timedSink, sdkmetric.Reader) {
	t.Helper()
	reader := sdkmetric.NewManualReader()
	settings := receivertest.NewNopSettings(NewFactory().Type())
	settings.MeterProvider = sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	sink := &timedSink{}
	next, err := consumer.NewMetrics(sink.consume)
	require.NoError(t, err)
	r, err := NewFactory().CreateMetrics(context.Background(), settings, cfg, next)
	require.NoError(t, err)
	require.NoError(t, r.Start(context.Background(), componenttest.NewNopHost()))
	t.Cleanup(func() { require.NoError(t, r.Shutdown(context.Background())) })
	return sink, reader
}

func retryCount(t *testing.T, reader sdkmetric.Reader, printer string) int64 {
	t.Helper()
	var rm metricdata.ResourceMetrics
	require.NoError(t, reader.Collect(context.Background(), &rm))
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if m.Name != retriesMetric {
				continue
			}
			sum, ok := m.Data.(metricdata.Sum[int64])
			require.True(t, ok)
			for _, dp := range sum.DataPoints {
				if v, found := dp.Attributes.Value("printer"); found && v.AsString() == printer {
					return dp.Value
				}
			}
		}
	}
	return 0
}

func TestRetryCounter_OneTimeoutThenAnswerCountsOneRetry(t *testing.T) {
	p := newFakePrinter(t, healthyAttrs()...)
	p.hangNext(1)
	sink, reader := startCounted(t, retryConfig(2*time.Second, 100*time.Millisecond, Printer{Name: "lab-a", Endpoint: p.endpoint()}))

	first := firstArrival(t, sink, "lab-a")

	assert.Equal(t, 1.0, first.point.value)
	assert.Equal(t, int64(1), retryCount(t, reader, "lab-a"))
}

func TestRetryCounter_TwoTimeoutsCountOneRetryAndReachableZero(t *testing.T) {
	p := newFakePrinter(t, healthyAttrs()...)
	p.hangNext(2)
	sink, reader := startCounted(t, retryConfig(2*time.Second, 100*time.Millisecond, Printer{Name: "lab-a", Endpoint: p.endpoint()}))

	first := firstArrival(t, sink, "lab-a")

	assert.Equal(t, 0.0, first.point.value)
	assert.Equal(t, int64(1), retryCount(t, reader, "lab-a"), "one retry attempt, not one per timeout")
}

func TestRetryCounter_HealthyPollCountsNothing(t *testing.T) {
	p := newFakePrinter(t, healthyAttrs()...)
	sink, reader := startCounted(t, retryConfig(2*time.Second, 100*time.Millisecond, Printer{Name: "lab-a", Endpoint: p.endpoint()}))

	first := firstArrival(t, sink, "lab-a")

	assert.Equal(t, 1.0, first.point.value)
	assert.Zero(t, retryCount(t, reader, "lab-a"))
}

func TestRetryCounter_ErrorThatIsNotATimeoutCountsNothing(t *testing.T) {
	p := newFakePrinter(t, healthyAttrs()...)
	p.set(0x0400, 0)
	sink, reader := startCounted(t, retryConfig(2*time.Second, 100*time.Millisecond, Printer{Name: "lab-a", Endpoint: p.endpoint()}))

	firstArrival(t, sink, "lab-a")

	assert.Zero(t, retryCount(t, reader, "lab-a"))
}

// The first request outlasts the interval, so no retry is made and none is counted.
func TestRetryCounter_FirstRequestThatUsedTheIntervalCountsNothing(t *testing.T) {
	p := newFakePrinter(t, healthyAttrs()...)
	p.hangNext(1)
	sink, reader := startCounted(t, retryConfig(150*time.Millisecond, 300*time.Millisecond, Printer{Name: "lab-a", Endpoint: p.endpoint()}))

	first := firstArrival(t, sink, "lab-a")

	assert.Equal(t, 0.0, first.point.value)
	assert.Zero(t, retryCount(t, reader, "lab-a"))
}

func TestRetryCounter_CountsPerPrinter(t *testing.T) {
	sleeper := newFakePrinter(t, healthyAttrs()...)
	sleeper.hangNext(1)
	fast := newFakePrinter(t, healthyAttrs()...)
	sink, reader := startCounted(t, retryConfig(2*time.Second, 100*time.Millisecond,
		Printer{Name: "sleeper", Endpoint: sleeper.endpoint()},
		Printer{Name: "fast", Endpoint: fast.endpoint()},
	))

	firstArrival(t, sink, "sleeper")
	firstArrival(t, sink, "fast")

	assert.Equal(t, int64(1), retryCount(t, reader, "sleeper"))
	assert.Zero(t, retryCount(t, reader, "fast"))
}
