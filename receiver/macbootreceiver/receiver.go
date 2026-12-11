// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package macbootreceiver

import (
	"context"
	"fmt"
	"sync"
	"time"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/receiver"
	"go.uber.org/zap"
)

const (
	scopeName   = "github.com/vladistan/otelcol-custom/receiver/macbootreceiver"
	metricBoot  = "system.boot.time"
	logSource   = "macos.boot"
	attrTime    = "macos.boot.time"
	attrCause   = "macos.boot.shutdown_cause"
	attrSource  = "log.source"
	bodyBooted  = "macOS booted"
	causeWords  = ", previous shutdown cause "
	bootAtWords = " at "
)

// bootSource reads the boot data.
type bootSource interface {
	BootTime(ctx context.Context) (time.Time, error)
	ShutdownCause(ctx context.Context) (int, error)
}

// systemSource reads the real macOS values; off macOS both reads fail.
type systemSource struct{}

func (systemSource) BootTime(context.Context) (time.Time, error) { return readBootTime() }

func (systemSource) ShutdownCause(ctx context.Context) (int, error) { return readShutdownCause(ctx) }

type bootReceiver struct {
	logger *zap.Logger
	cfg    *Config
	src    bootSource

	mu      sync.Mutex
	metrics consumer.Metrics
	logs    consumer.Logs
	started int
	cancel  context.CancelFunc
	wg      sync.WaitGroup
}

func newReceiver(settings receiver.Settings, cfg *Config, src bootSource) *bootReceiver {
	return &bootReceiver{logger: settings.Logger, cfg: cfg, src: src}
}

func (r *bootReceiver) setMetrics(next consumer.Metrics) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.metrics = next
}

func (r *bootReceiver) setLogs(next consumer.Logs) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.logs = next
}

// Start begins the one-time read on the first call. The read runs on its own
// context: the one the host passes may end once Start returns.
func (r *bootReceiver) Start(context.Context, component.Host) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.started++
	if r.started > 1 {
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel = cancel
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		r.emit(ctx)
	}()
	return nil
}

// Shutdown cancels the read when the last pipeline shuts down.
func (r *bootReceiver) Shutdown(context.Context) error {
	r.mu.Lock()
	r.started--
	last := r.started <= 0
	cancel := r.cancel
	r.mu.Unlock()
	if !last {
		return nil
	}
	if cancel != nil {
		cancel()
	}
	r.wg.Wait()
	forget(r.cfg)
	return nil
}

// emit reads both values once and sends what is known. Nothing known, nothing sent.
func (r *bootReceiver) emit(ctx context.Context) {
	boot, err := r.src.BootTime(ctx)
	bootOK := err == nil
	if !bootOK {
		r.logger.Warn("Cannot read the boot time", zap.Error(err))
	}
	cause, err := r.src.ShutdownCause(ctx)
	causeOK := err == nil
	if !causeOK {
		r.logger.Warn("Cannot read the previous shutdown cause", zap.Error(err))
	}
	if ctx.Err() != nil || (!bootOK && !causeOK) {
		return
	}

	r.mu.Lock()
	metrics, logs := r.metrics, r.logs
	r.mu.Unlock()
	now := time.Now()
	sendCtx := context.WithoutCancel(ctx)

	if bootOK && metrics != nil {
		if err := metrics.ConsumeMetrics(sendCtx, buildMetrics(boot, now)); err != nil {
			r.logger.Error("Failed to send the boot time metric", zap.Error(err))
		}
	}
	if logs != nil {
		if err := logs.ConsumeLogs(sendCtx, buildLogs(boot, bootOK, cause, causeOK, now)); err != nil {
			r.logger.Error("Failed to send the boot record", zap.Error(err))
		}
	}
}

func buildMetrics(boot, now time.Time) pmetric.Metrics {
	md := pmetric.NewMetrics()
	sm := md.ResourceMetrics().AppendEmpty().ScopeMetrics().AppendEmpty()
	sm.Scope().SetName(scopeName)
	m := sm.Metrics().AppendEmpty()
	m.SetName(metricBoot)
	m.SetUnit("s")
	m.SetDescription("Time the system booted, in Unix seconds.")
	dp := m.SetEmptyGauge().DataPoints().AppendEmpty()
	dp.SetTimestamp(pcommon.NewTimestampFromTime(now))
	dp.SetDoubleValue(float64(boot.Unix()) + float64(boot.Nanosecond())/1e9)
	return md
}

func buildLogs(boot time.Time, bootOK bool, cause int, causeOK bool, now time.Time) plog.Logs {
	ld := plog.NewLogs()
	sl := ld.ResourceLogs().AppendEmpty().ScopeLogs().AppendEmpty()
	sl.Scope().SetName(scopeName)
	rec := sl.LogRecords().AppendEmpty()
	rec.SetTimestamp(pcommon.NewTimestampFromTime(now))
	rec.SetObservedTimestamp(pcommon.NewTimestampFromTime(now))
	rec.SetSeverityNumber(plog.SeverityNumberInfo)
	rec.SetSeverityText("INFO")
	rec.Attributes().PutStr(attrSource, logSource)

	body := bodyBooted
	if bootOK {
		ts := boot.UTC().Format(time.RFC3339)
		body += bootAtWords + ts
		rec.Attributes().PutStr(attrTime, ts)
	}
	if causeOK {
		body += fmt.Sprintf("%s%d", causeWords, cause)
		rec.Attributes().PutInt(attrCause, int64(cause))
	}
	rec.Body().SetStr(body)
	return ld
}
