// Copyright 2026 V-Lad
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
