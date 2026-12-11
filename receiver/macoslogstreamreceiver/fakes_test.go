// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// cspell:ignore macos
package macoslogstreamreceiver

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.opentelemetry.io/collector/extension/xextension/storage"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/receiver/receivertest"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

const wait = 5 * time.Second

var testNow = time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

// Every line below is INVENTED, with made-up names, ids, messages and times. No line of a real log is used.
func line(t testing.TB, at time.Time, message string) string {
	t.Helper()
	return machLine(t, at, at.UnixNano(), message)
}

// machLine is a line whose machTimestamp is given apart from its wall time: `log stream` and
// `log show` print different wall times for one event.
func machLine(t testing.TB, at time.Time, mach int64, message string) string {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"timestamp": at.Format("2006-01-02 15:04:05.000000-0700"), "messageType": "Error",
		"machTimestamp": mach, "processID": 123, "threadID": 4242, "eventMessage": message,
	})
	require.NoError(t, err)
	return string(raw)
}

// inventedBootUUID is a made-up boot id.
func inventedBootUUID() string {
	return strings.Join([]string{strings.Repeat("A", 8), strings.Repeat("B", 4), strings.Repeat("C", 4), strings.Repeat("D", 4), strings.Repeat("E", 12)}, "-")
}

// withBootUUID adds the boot id field to a line; id may be empty.
func withBootUUID(t testing.TB, raw, id string) string {
	t.Helper()
	var fields map[string]any
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.UseNumber()
	require.NoError(t, decoder.Decode(&fields))
	fields["bootUUID"] = id
	out, err := json.Marshal(fields)
	require.NoError(t, err)
	return string(out)
}

const (
	headerLine = `Filtering the log data using "messageType == 'fault'"`
	finishLine = `{"count":1,"finished":1}`
	dropLine   = "=== Messages dropped during live streaming (use `log show` to see what they were)"
)

type fakeChild struct {
	args   []string
	out    *io.PipeWriter
	notice func(string) bool
	exited chan struct{}
	once   sync.Once
	result error
}

// fail ends the child with an exit error.
func (c *fakeChild) fail(err error) {
	c.result = err
	c.exit()
}

func (c *fakeChild) write(t testing.TB, lines ...string) {
	t.Helper()
	for _, l := range lines {
		_, err := c.out.Write([]byte(l + "\n"))
		require.NoError(t, err)
	}
}

func (c *fakeChild) exit() {
	c.once.Do(func() {
		_ = c.out.Close()
		close(c.exited)
	})
}

// fakeLog records each start of the log command; a canceled context ends the child as a kill would.
type fakeLog struct {
	started chan *fakeChild
	mu      sync.Mutex
	err     error
	// silent leaves a stream child unattached until the test writes to it.
	silent bool
}

func newFakeLog() *fakeLog { return &fakeLog{started: make(chan *fakeChild, 32)} }

func (f *fakeLog) start(ctx context.Context, args []string, notice func(string) bool) (*process, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	r, w := io.Pipe()
	c := &fakeChild{args: args, out: w, notice: notice, exited: make(chan struct{})}
	context.AfterFunc(ctx, c.exit)
	if args[0] == "stream" && !f.silent {
		go func() { _, _ = w.Write([]byte("\n")) }() // an empty line shows the stream attached
	}
	f.started <- c
	return &process{output: r, wait: func() error { <-c.exited; return c.result }}, nil
}

func (f *fakeLog) next(t testing.TB) *fakeChild {
	t.Helper()
	select {
	case c := <-f.started:
		return c
	case <-time.After(wait):
		t.Fatal("no log child was started")
		return nil
	}
}

func (f *fakeLog) none(t testing.TB) {
	t.Helper()
	select {
	case c := <-f.started:
		t.Fatalf("unexpected start: %s", strings.Join(c.args, " "))
	case <-time.After(100 * time.Millisecond):
	}
}

type timer struct {
	delay time.Duration
	fire  chan time.Time
}

type fakeClock struct {
	mu     sync.Mutex
	now    time.Time
	timers chan timer
}

func newFakeClock() *fakeClock { return &fakeClock{now: testNow, timers: make(chan timer, 32)} }

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) After(d time.Duration) <-chan time.Time {
	t := timer{delay: d, fire: make(chan time.Time, 1)}
	c.timers <- t
	return t.fire
}

func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func (c *fakeClock) nextTimer(t testing.TB) timer {
	t.Helper()
	select {
	case timer := <-c.timers:
		return timer
	case <-time.After(wait):
		t.Fatal("no restart delay was requested")
		return timer{}
	}
}

type fakeStorage struct {
	component.StartFunc
	component.ShutdownFunc
	mu             sync.Mutex
	values         map[string][]byte
	getErr, setErr error
}

func newFakeStorage() *fakeStorage { return &fakeStorage{values: map[string][]byte{}} }

func (s *fakeStorage) GetClient(context.Context, component.Kind, component.ID, string) (storage.Client, error) {
	return s, nil
}

func (s *fakeStorage) Get(_ context.Context, key string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.values[key], s.getErr
}

func (s *fakeStorage) Set(_ context.Context, key string, value []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.setErr == nil {
		s.values[key] = value
	}
	return s.setErr
}

func (s *fakeStorage) Delete(context.Context, string) error               { return nil }
func (s *fakeStorage) Batch(context.Context, ...*storage.Operation) error { return nil }
func (s *fakeStorage) Close(context.Context) error                        { return nil }

func (s *fakeStorage) saved(t testing.TB) time.Time {
	t.Helper()
	raw, err := s.Get(context.Background(), cursorKey)
	require.NoError(t, err)
	if raw == nil {
		return time.Time{}
	}
	at, err := time.Parse(time.RFC3339Nano, string(raw))
	require.NoError(t, err)
	return at
}

type host struct {
	extensions map[component.ID]component.Component
}

func (h host) GetExtensions() map[component.ID]component.Component { return h.extensions }

var storageID = component.MustNewID("file_storage")

type fixture struct {
	receiver *logStreamReceiver
	log      *fakeLog
	clock    *fakeClock
	store    *fakeStorage
	sink     *consumertest.LogsSink
	tel      *componenttest.Telemetry
	logged   *observer.ObservedLogs
}

func newFixture(t *testing.T, change func(*Config)) *fixture {
	t.Helper()
	cfg := NewFactory().CreateDefaultConfig().(*Config)
	id := storageID
	cfg.StorageID = &id
	if change != nil {
		change(cfg)
	}
	fx := &fixture{log: newFakeLog(), clock: newFakeClock(), store: newFakeStorage(), sink: &consumertest.LogsSink{}, tel: componenttest.NewTelemetry()}
	t.Cleanup(func() { require.NoError(t, fx.tel.Shutdown(context.Background())) })
	settings := receivertest.NewNopSettings(NewFactory().Type())
	settings.TelemetrySettings = fx.tel.NewTelemetrySettings()
	core, logged := observer.New(zap.WarnLevel)
	settings.Logger, fx.logged = zap.New(core), logged
	r, err := newReceiver(settings, cfg, fx.sink, fx.log.start, fx.clock)
	require.NoError(t, err)
	fx.receiver = r
	return fx
}

func (fx *fixture) persist(at time.Time) {
	fx.store.values[cursorKey] = []byte(at.Format(time.RFC3339Nano))
}

func (fx *fixture) start(t *testing.T) {
	t.Helper()
	h := host{extensions: map[component.ID]component.Component{storageID: fx.store}}
	require.NoError(t, fx.receiver.Start(context.Background(), h))
	t.Cleanup(func() { fx.stop(t) })
}

func (fx *fixture) stop(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	require.NoError(t, fx.receiver.Shutdown(ctx))
}

// blockedSink holds each record whose Body has word until the context ends.
type blockedSink struct {
	*consumertest.LogsSink
	word    string
	entered chan struct{}
}

func (s *blockedSink) ConsumeLogs(ctx context.Context, logs plog.Logs) error {
	if strings.Contains(logs.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(0).Body().Str(), s.word) {
		s.entered <- struct{}{}
		<-ctx.Done()
		return ctx.Err()
	}
	return s.LogsSink.ConsumeLogs(ctx, logs)
}

// refusals fails the first calls with err, then hands records to the sink.
type refusals struct {
	*consumertest.LogsSink
	mu    sync.Mutex
	count int
	err   error
}

func (r *refusals) ConsumeLogs(ctx context.Context, logs plog.Logs) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.count > 0 {
		r.count--
		return r.err
	}
	return r.LogsSink.ConsumeLogs(ctx, logs)
}

func (fx *fixture) refuse(count int, err error) {
	fx.receiver.next = &refusals{LogsSink: fx.sink, count: count, err: err}
}

func (fx *fixture) records() []plog.LogRecord {
	var out []plog.LogRecord
	for _, logs := range fx.sink.AllLogs() {
		out = append(out, logs.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(0))
	}
	return out
}

func (fx *fixture) waitRecords(t *testing.T, n int) []plog.LogRecord {
	t.Helper()
	require.Eventually(t, func() bool { return fx.sink.LogRecordCount() >= n }, wait, time.Millisecond)
	return fx.records()
}

// counter sums a counter, keyed by its reason attribute; a counter with no attribute uses the empty key.
func (fx *fixture) counter(name string) map[string]int64 {
	out := map[string]int64{}
	m, err := fx.tel.GetMetric(name)
	if err != nil {
		return out
	}
	for _, point := range m.Data.(metricdata.Sum[int64]).DataPoints {
		reason, _ := point.Attributes.Value("reason")
		out[reason.AsString()] += point.Value
	}
	return out
}

func (fx *fixture) waitCounter(t *testing.T, name string, want map[string]int64) {
	t.Helper()
	require.Eventually(t, func() bool { return assertEqualMaps(fx.counter(name), want) }, wait, time.Millisecond,
		"%s = %v, want %v", name, fx.counter(name), want)
}

func assertEqualMaps(a, b map[string]int64) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}
