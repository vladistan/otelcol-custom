// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package macmempressurereceiver

import (
	"context"
	"sync"
	"time"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/receiver"
	"go.uber.org/zap"
)

const (
	scopeName     = "github.com/vladistan/otelcol-custom/receiver/macmempressurereceiver"
	metricLevel   = "system.memory.pressure.level"
	metricPercent = "system.memory.available.percent"
	sysctlLevel   = "kern.memorystatus_vm_pressure_level"
	sysctlPercent = "kern.memorystatus_level"
)

// levelStates maps the raw kernel pressure level to the state attribute.
var levelStates = map[uint32]string{1: "normal", 2: "warning", 4: "critical"}

// sysctlReader reads one unsigned 32-bit sysctl value by name.
type sysctlReader func(name string) (uint32, error)

type memReceiver struct {
	logger   *zap.Logger
	config   *Config
	consumer consumer.Metrics
	read     sysctlReader

	cancel context.CancelFunc
	wg     sync.WaitGroup

	// The fields below belong to the collect goroutine.
	levelFailed   bool
	percentFailed bool
}

func newReceiver(settings receiver.Settings, cfg *Config, next consumer.Metrics, read sysctlReader) *memReceiver {
	return &memReceiver{logger: settings.Logger, config: cfg, consumer: next, read: read}
}

// Start runs the loop on its own context: the one the host passes may end once Start returns.
func (r *memReceiver) Start(_ context.Context, _ component.Host) error {
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel = cancel
	r.wg.Add(1)
	go r.collect(ctx)
	r.logger.Info("macOS memory pressure receiver started",
		zap.Duration("collection_interval", r.config.CollectionInterval))
	return nil
}

func (r *memReceiver) Shutdown(context.Context) error {
	if r.cancel != nil {
		r.cancel()
	}
	r.wg.Wait()
	return nil
}

func (r *memReceiver) collect(ctx context.Context) {
	defer r.wg.Done()
	ticker := time.NewTicker(r.config.CollectionInterval)
	defer ticker.Stop()
	r.scrapeAndSend(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			r.scrapeAndSend(ctx)
		}
	}
}

func (r *memReceiver) scrapeAndSend(ctx context.Context) {
	md := r.scrape(time.Now())
	if ctx.Err() != nil || md.DataPointCount() == 0 {
		return
	}
	if err := r.consumer.ConsumeMetrics(context.WithoutCancel(ctx), md); err != nil {
		r.logger.Error("Failed to send memory pressure metrics", zap.Error(err))
	}
}

// scrape reads both sysctl values. A failed read drops that metric only and
// is logged once until the next good read. A level other than 1, 2 or 4 keeps
// its raw value with state unknown.
func (r *memReceiver) scrape(at time.Time) pmetric.Metrics {
	md := pmetric.NewMetrics()
	sm := md.ResourceMetrics().AppendEmpty().ScopeMetrics().AppendEmpty()
	sm.Scope().SetName(scopeName)
	ts := pcommon.NewTimestampFromTime(at)

	if level, ok := r.readLevel(); ok {
		dp := addGauge(sm, metricLevel, "1", "Memory pressure level reported by the kernel: 1 normal, 2 warning, 4 critical; any other value has state unknown.")
		dp.SetTimestamp(ts)
		dp.SetIntValue(int64(level))
		state, known := levelStates[level]
		if !known {
			state = "unknown"
		}
		dp.Attributes().PutStr("state", state)
	}
	if pct, ok := r.readPercent(); ok {
		dp := addGauge(sm, metricPercent, "%", "Percent of memory the kernel reports as available.")
		dp.SetTimestamp(ts)
		dp.SetIntValue(int64(pct))
	}
	return md
}

func (r *memReceiver) readLevel() (uint32, bool) {
	level, err := r.read(sysctlLevel)
	if err != nil {
		if !r.levelFailed {
			r.logger.Warn("Cannot read the memory pressure level", zap.String("sysctl", sysctlLevel), zap.Error(err))
		}
		r.levelFailed = true
		return 0, false
	}
	r.levelFailed = false
	return level, true
}

func (r *memReceiver) readPercent() (uint32, bool) {
	pct, err := r.read(sysctlPercent)
	if err != nil {
		if !r.percentFailed {
			r.logger.Warn("Cannot read the available memory percent", zap.String("sysctl", sysctlPercent), zap.Error(err))
		}
		r.percentFailed = true
		return 0, false
	}
	r.percentFailed = false
	return pct, true
}

func addGauge(sm pmetric.ScopeMetrics, name, unit, desc string) pmetric.NumberDataPoint {
	m := sm.Metrics().AppendEmpty()
	m.SetName(name)
	m.SetUnit(unit)
	m.SetDescription(desc)
	return m.SetEmptyGauge().DataPoints().AppendEmpty()
}
