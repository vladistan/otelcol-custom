// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package heartbeatreceiver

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
	scopeName     = "github.com/vladistan/otelcol-custom/receiver/heartbeatreceiver"
	metricName    = "otelcol.edge.heartbeat"
	metricUnit    = "1"
	attrStartTime = "collector.start_time"
)

// ticker is the part of time.Ticker the loop uses; tests replace it.
type ticker interface {
	C() <-chan time.Time
	Stop()
}

type timeTicker struct{ *time.Ticker }

func (t timeTicker) C() <-chan time.Time { return t.Ticker.C }

func newTimeTicker(d time.Duration) ticker { return timeTicker{time.NewTicker(d)} }

type heartbeatReceiver struct {
	logger    *zap.Logger
	config    *Config
	consumer  consumer.Metrics
	now       func() time.Time
	newTicker func(time.Duration) ticker

	cancel context.CancelFunc
	wg     sync.WaitGroup
}

func newReceiver(settings receiver.Settings, cfg *Config, next consumer.Metrics, now func() time.Time, newTicker func(time.Duration) ticker) *heartbeatReceiver {
	return &heartbeatReceiver{logger: settings.Logger, config: cfg, consumer: next, now: now, newTicker: newTicker}
}

// Start runs the loop on its own context: the one the host passes may end once Start returns.
// The start time is taken here and stays the same for every point of this instance.
func (r *heartbeatReceiver) Start(_ context.Context, _ component.Host) error {
	started := r.now().UTC().Format(time.RFC3339)
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel = cancel
	tk := r.newTicker(r.config.CollectionInterval)
	r.wg.Add(1)
	go r.run(ctx, tk, started)
	r.logger.Info("heartbeat receiver started", zap.Duration("collection_interval", r.config.CollectionInterval))
	return nil
}

func (r *heartbeatReceiver) Shutdown(context.Context) error {
	if r.cancel != nil {
		r.cancel()
	}
	r.wg.Wait()
	return nil
}

func (r *heartbeatReceiver) run(ctx context.Context, tk ticker, started string) {
	defer r.wg.Done()
	defer tk.Stop()
	r.send(ctx, started)
	for {
		select {
		case <-ctx.Done():
			return
		case <-tk.C():
			r.send(ctx, started)
		}
	}
}

func (r *heartbeatReceiver) send(ctx context.Context, started string) {
	if ctx.Err() != nil {
		return
	}
	md := pmetric.NewMetrics()
	sm := md.ResourceMetrics().AppendEmpty().ScopeMetrics().AppendEmpty()
	sm.Scope().SetName(scopeName)
	m := sm.Metrics().AppendEmpty()
	m.SetName(metricName)
	m.SetUnit(metricUnit)
	m.SetDescription("Heartbeat of the collector: 1 every collection interval; collector.start_time is when this collector instance started.")
	dp := m.SetEmptyGauge().DataPoints().AppendEmpty()
	dp.SetTimestamp(pcommon.NewTimestampFromTime(r.now()))
	dp.SetIntValue(1)
	dp.Attributes().PutStr(attrStartTime, started)
	if err := r.consumer.ConsumeMetrics(context.WithoutCancel(ctx), md); err != nil {
		r.logger.Error("Failed to send the heartbeat", zap.Error(err))
	}
}
