// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// cspell:ignore macos

package macoslogstreamreceiver

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/consumer/consumererror"
	"go.opentelemetry.io/collector/extension/xextension/storage"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/receiver"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.uber.org/zap"
)

const (
	logSource = "macos.unified"
	scopeName = "github.com/vladistan/otelcol-custom/receiver/macoslogstreamreceiver"
	cursorKey = "last_event_time"
	recentKey = "recent_events"
	// defaultSaveInterval bounds the storage writes; a collector killed hard repeats at most this much.
	defaultSaveInterval = 5 * time.Second
	// attachWait is how long a backfill waits for the stream before it runs anyway.
	attachWait = 10 * time.Second
	// A refused record is offered again after a delay that doubles between these.
	retryMinDelay = 100 * time.Millisecond
	retryMaxDelay = 5 * time.Second

	counterRestarts      = "otelcol_macos_log_stream_restarts"
	counterLines         = "otelcol_macos_log_stream_lines"
	counterParseFailures = "otelcol_macos_log_stream_parse_failures"
	counterDropped       = "otelcol_macos_log_stream_dropped_notices"
	counterRejected      = "otelcol_macos_log_stream_rejected_records"

	reasonHeader    = "header"
	reasonMalformed = "malformed"
	reasonOversize  = "oversize"
)

type clock interface {
	Now() time.Time
	After(d time.Duration) <-chan time.Time
}

type systemClock struct{}

func (systemClock) Now() time.Time                         { return time.Now() }
func (systemClock) After(d time.Duration) <-chan time.Time { return time.After(d) }

type counters struct {
	restarts, lines, parseFailures, dropped, rejected metric.Int64Counter
}

func newCounters(provider metric.MeterProvider) (counters, error) {
	meter := provider.Meter(scopeName)
	var c counters
	for _, spec := range []struct {
		target            *metric.Int64Counter
		name, description string
	}{
		{&c.restarts, counterRestarts, "Restarts of the log stream child."},
		{&c.lines, counterLines, "Lines read from the log command."},
		{&c.parseFailures, counterParseFailures, "Lines skipped, by reason."},
		{&c.dropped, counterDropped, "Notices that the log command dropped messages."},
		{&c.rejected, counterRejected, "Records dropped after a permanent pipeline error."},
	} {
		counter, err := meter.Int64Counter(spec.name, metric.WithDescription(spec.description))
		if err != nil {
			return c, fmt.Errorf("create %s: %w", spec.name, err)
		}
		*spec.target = counter
	}
	return c, nil
}

type logStreamReceiver struct {
	id       component.ID
	cfg      *Config
	logger   *zap.Logger
	next     consumer.Logs
	start    starter
	clock    clock
	counters counters
	position *position
	// attachWait is a field so that a test can shorten it.
	attachWait time.Duration

	cancel context.CancelFunc
	done   chan struct{}

	saveMu  sync.Mutex
	client  storage.Client
	saved   time.Time
	savedAt time.Time
}

func newReceiver(settings receiver.Settings, cfg *Config, next consumer.Logs, start starter, clk clock) (*logStreamReceiver, error) {
	c, err := newCounters(settings.MeterProvider)
	if err != nil {
		return nil, err
	}
	return &logStreamReceiver{
		id: settings.ID, cfg: cfg, logger: settings.Logger, next: next, start: start, clock: clk, counters: c, position: newPosition(), attachWait: attachWait,
	}, nil
}

// Start loads the saved time and begins to follow the log in the background.
func (r *logStreamReceiver) Start(ctx context.Context, host component.Host) error {
	if err := r.openStorage(ctx, host); err != nil {
		return err
	}
	run, cancel := context.WithCancel(context.Background())
	r.cancel, r.done = cancel, make(chan struct{})
	go func() {
		defer close(r.done)
		r.run(run)
	}()
	return nil
}

// Shutdown ends the log children, waits for them and saves the time of the last event.
func (r *logStreamReceiver) Shutdown(ctx context.Context) error {
	if r.cancel == nil {
		return nil
	}
	r.cancel()
	select {
	case <-r.done:
	case <-ctx.Done():
		return fmt.Errorf("wait for the log command to end: %w", ctx.Err())
	}
	r.cancel = nil
	if r.client == nil {
		return nil
	}
	return errors.Join(r.save(ctx, true), r.client.Close(ctx))
}

func (r *logStreamReceiver) openStorage(ctx context.Context, host component.Host) error {
	if r.cfg.StorageID == nil {
		return nil
	}
	extension, ok := host.GetExtensions()[*r.cfg.StorageID].(storage.Extension)
	if !ok {
		return fmt.Errorf("storage extension %q not found", r.cfg.StorageID.String())
	}
	client, err := extension.GetClient(ctx, component.KindReceiver, r.id, "")
	if err != nil {
		return fmt.Errorf("storage client: %w", err)
	}
	r.client = client
	raw, err := client.Get(ctx, cursorKey)
	if err != nil {
		return errors.Join(fmt.Errorf("read the saved event time: %w", err), client.Close(ctx))
	}
	if len(raw) == 0 {
		return nil
	}
	at, err := time.Parse(time.RFC3339Nano, string(raw))
	if err != nil {
		r.logger.Warn("The saved event time is not a time, starting without a backfill", zap.Error(err))
		return nil
	}
	recent, err := client.Get(ctx, recentKey)
	if err != nil {
		return errors.Join(fmt.Errorf("read the saved event keys: %w", err), client.Close(ctx))
	}
	r.saved = at
	if err := r.position.restore(at, recent); err != nil {
		r.logger.Warn("The saved event keys are unusable, a backfill may skip or repeat events near the saved time", zap.Error(err))
	}
	return nil
}

// save writes the resume time when it moved; unless forced, at most once per save_interval.
func (r *logStreamReceiver) save(ctx context.Context, force bool) error {
	r.saveMu.Lock()
	defer r.saveMu.Unlock()
	at, now := r.position.resume(), r.clock.Now()
	if r.client == nil || at.IsZero() || (!force && now.Sub(r.savedAt) < r.cfg.SaveInterval) {
		return nil
	}
	// The keys go first: with old time and new keys a backfill repeats nothing.
	if err := r.client.Set(ctx, recentKey, r.position.snapshot(r.cfg.MaxSavedKeys)); err != nil {
		return fmt.Errorf("save the event keys: %w", err)
	}
	if err := r.client.Set(ctx, cursorKey, []byte(at.Format(time.RFC3339Nano))); err != nil {
		return fmt.Errorf("save the event time: %w", err)
	}
	r.saved, r.savedAt = at, now
	return nil
}

// checkpoint saves while the receiver runs; a failed write is tried again with a later event.
func (r *logStreamReceiver) checkpoint(ctx context.Context, force bool) {
	if err := r.save(ctx, force); err != nil {
		r.logger.Warn("Cannot save the event time", zap.Error(err))
	}
}

// run keeps one stream child alive until ctx ends, with a growing delay between starts.
func (r *logStreamReceiver) run(ctx context.Context) {
	delay := r.cfg.RestartMinDelay
	for {
		began := r.clock.Now()
		r.cycle(ctx)
		if ctx.Err() != nil {
			return
		}
		r.checkpoint(ctx, true)
		if r.clock.Now().Sub(began) >= r.cfg.RestartMaxDelay {
			delay = r.cfg.RestartMinDelay
		}
		select {
		case <-ctx.Done():
			return
		case <-r.clock.After(delay):
		}
		delay = min(2*delay, r.cfg.RestartMaxDelay)
		r.counters.restarts.Add(ctx, 1)
	}
}

// cycle follows one stream child to its end, with a backfill beside it. The
// stream starts first, so no event falls between the two.
func (r *logStreamReceiver) cycle(ctx context.Context) {
	ctx, cancel := context.WithCancel(ctx)
	var backfill sync.WaitGroup
	defer backfill.Wait()
	defer cancel()

	r.position.clamp(r.clock.Now())
	if r.cfg.MaxLogAge == 0 {
		r.position.forget()
	}
	since := r.position.resume()
	wanted := r.cfg.MaxLogAge > 0 && !since.IsZero()
	var edge time.Time
	if wanted {
		edge = r.position.edge(since)
		r.position.begin(since)
	}
	child := r.position.nextChild()
	stream, err := r.start(ctx, []string{"stream", "--style", "ndjson", "--predicate", r.cfg.Predicate}, r.notice(ctx))
	if err != nil {
		r.logger.Warn("Cannot start log stream", zap.Error(err))
		return
	}
	attached := make(chan struct{})
	stream.output = &signalReader{input: stream.output, signal: attached}
	if wanted {
		backfill.Go(func() { r.backfill(ctx, edge, attached) })
	}
	err = r.follow(ctx, stream, reading{child: child})
	if ctx.Err() == nil {
		r.logger.Warn("The log stream child ended, restarting it", zap.Error(err))
	}
}

// signalReader closes signal at the first output: `log stream` prints its header when it has attached.
type signalReader struct {
	input  io.Reader
	signal chan struct{}
	once   sync.Once
}

func (s *signalReader) Read(buffer []byte) (int, error) {
	n, err := s.input.Read(buffer)
	if n > 0 {
		s.once.Do(func() { close(s.signal) })
	}
	return n, err
}

// backfill runs log show until a run that began after the stream attached
// succeeds, or ctx ends. A run reads little past its own start, so an earlier one
// leaves a gap. Until then the resume time stays at the last event delivered.
func (r *logStreamReceiver) backfill(ctx context.Context, edge time.Time, attached <-chan struct{}) {
	select {
	case <-ctx.Done():
		return
	case <-attached:
	case <-time.After(r.attachWait):
		r.logger.Warn("log stream has not attached yet, running a backfill that will be repeated", zap.Duration("waited", r.attachWait))
	}
	delay := r.cfg.RestartMinDelay
	for {
		covered := isClosed(attached)
		err := r.show(ctx, edge)
		if ctx.Err() != nil {
			return
		}
		switch {
		case err != nil:
			r.logger.Warn("The backfill with log show failed, trying again", zap.Error(err), zap.Duration("delay", delay))
			select {
			case <-ctx.Done():
				return
			case <-r.clock.After(delay):
			}
			delay = min(2*delay, r.cfg.RestartMaxDelay)
		case covered:
			r.position.finish()
			r.checkpoint(ctx, false)
			return
		default:
			select {
			case <-ctx.Done():
				return
			case <-attached:
			}
		}
		// A later run never reads further back than an earlier one.
		if next := r.position.edge(r.position.resume()); next.After(edge) {
			edge = next
		}
	}
}

func isClosed(signal <-chan struct{}) bool {
	select {
	case <-signal:
		return true
	default:
		return false
	}
}

func (r *logStreamReceiver) show(ctx context.Context, edge time.Time) error {
	if oldest := r.clock.Now().Add(-r.cfg.MaxLogAge); edge.Before(oldest) {
		edge = oldest
	}
	child := r.position.nextChild()
	show, err := r.start(ctx, []string{"show", "--style", "ndjson", "--predicate", r.cfg.Predicate, "--start", startArg(edge)}, r.notice(ctx))
	if err != nil {
		return err
	}
	return r.follow(ctx, show, reading{child: child, backfill: true, edge: edge})
}

// startArg formats t for `log show --start`, which reads whole seconds and a zone offset.
func startArg(t time.Time) string { return t.Local().Format(timeLayout) }

// reading describes the child whose lines are handled.
type reading struct {
	child    int
	backfill bool
	// edge is the time up to which a backfill skips every event.
	edge time.Time
}

// follow reads a child to its end. It drains the output even after ctx ends, so that the child can exit.
func (r *logStreamReceiver) follow(ctx context.Context, child *process, from reading) error {
	readErr := readLines(child.output, r.cfg.MaxLineBytes, func(line []byte, oversize bool) {
		if ctx.Err() == nil {
			r.handle(ctx, from, line, oversize)
		}
	})
	return errors.Join(child.wait(), readErr)
}

// notice counts the drop notices that a child writes to stderr.
func (r *logStreamReceiver) notice(ctx context.Context) func(string) bool {
	return func(text string) bool {
		if !isDropNotice(text) {
			return false
		}
		r.counters.dropped.Add(ctx, 1)
		return true
	}
}

func (r *logStreamReceiver) handle(ctx context.Context, from reading, line []byte, oversize bool) {
	r.counters.lines.Add(ctx, 1)
	if oversize {
		r.skip(ctx, reasonOversize)
		return
	}
	kind, e := classify(line)
	switch kind {
	case kindHeader:
		r.skip(ctx, reasonHeader)
	case kindMalformed:
		r.skip(ctx, reasonMalformed)
	case kindDropped:
		r.counters.dropped.Add(ctx, 1)
	case kindFinished:
	case kindRecord:
		r.emit(ctx, from, line, &e)
	}
}

func (r *logStreamReceiver) skip(ctx context.Context, reason string) {
	r.counters.parseFailures.Add(ctx, 1, metric.WithAttributes(attribute.String("reason", reason)))
}

func (r *logStreamReceiver) emit(ctx context.Context, from reading, line []byte, e *entry) {
	at := e.at()
	if from.backfill && !at.IsZero() && !at.After(from.edge) {
		return
	}
	key := keyOf(e)
	if !r.position.claim(from.child, key, at) {
		return
	}
	if !r.deliver(ctx, line, e, at) {
		r.position.release(key)
		return
	}
	r.position.done(key, at, from.backfill)
	r.checkpoint(ctx, false)
}

// deliver offers the record until the pipeline takes it or rejects it for good,
// and is false only when ctx ends first. While it waits, `log` may drop messages.
func (r *logStreamReceiver) deliver(ctx context.Context, line []byte, e *entry, at time.Time) bool {
	delay := retryMinDelay
	for {
		err := r.next.ConsumeLogs(ctx, r.record(line, e, at))
		switch {
		case err == nil:
			return true
		case consumererror.IsPermanent(err):
			r.logger.Error("The pipeline rejected a unified log record, dropping it", zap.Error(err))
			r.counters.rejected.Add(ctx, 1)
			return true
		}
		if delay == retryMinDelay {
			r.logger.Warn("The pipeline refused a unified log record, trying again", zap.Error(err))
		}
		select {
		case <-ctx.Done():
			return false
		case <-r.clock.After(delay):
		}
		delay = min(2*delay, retryMaxDelay)
	}
}

// record builds a new batch for each attempt, because a processor may change the one it was given.
func (r *logStreamReceiver) record(line []byte, e *entry, at time.Time) plog.Logs {
	logs := plog.NewLogs()
	record := logs.ResourceLogs().AppendEmpty().ScopeLogs().AppendEmpty().LogRecords().AppendEmpty()
	record.Body().SetStr(string(line))
	record.SetObservedTimestamp(pcommon.NewTimestampFromTime(r.clock.Now()))
	if !at.IsZero() {
		record.SetTimestamp(pcommon.NewTimestampFromTime(at))
	}
	if e.MessageType != "" {
		record.SetSeverityText(e.MessageType)
		record.SetSeverityNumber(severityOf(e.MessageType))
	}
	record.Attributes().PutStr("log.source", logSource)
	return logs
}
