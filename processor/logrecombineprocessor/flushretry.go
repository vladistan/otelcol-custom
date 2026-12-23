// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package logrecombineprocessor

import (
	"context"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/otel/metric"
	"go.uber.org/zap"
)

const (
	flushFailedMetric  = "otelcol_logrecombine_flush_failed"
	flushDroppedMetric = "otelcol_logrecombine_flush_dropped"
	// maxFlushRetries is the number of retries of a batch the next consumer rejected. The batch
	// is dropped when the retry after the last one fails too.
	maxFlushRetries = 3
)

type flushTelemetry struct {
	failed, dropped metric.Int64Counter
}

func newFlushTelemetry(ts component.TelemetrySettings) (*flushTelemetry, error) {
	meter := ts.MeterProvider.Meter(scopeName)
	failed, err := meter.Int64Counter(flushFailedMetric,
		metric.WithDescription("Records of timer flush batches the next consumer rejected."), metric.WithUnit("{record}"))
	if err != nil {
		return nil, err
	}
	dropped, err := meter.Int64Counter(flushDroppedMetric,
		metric.WithDescription("Records of timer flush batches dropped after the retries failed."), metric.WithUnit("{record}"))
	if err != nil {
		return nil, err
	}
	return &flushTelemetry{failed: failed, dropped: dropped}, nil
}

// heldBatch is a timer flush batch the next consumer rejected, with the number of rejections.
type heldBatch struct {
	logs     plog.Logs
	failures int
}

// sendStale passes on the held batches in the order they failed, then the new batch. A batch that
// fails goes back on hold, or is dropped after its last retry.
func (p *logsProcessor) sendStale(logs plog.Logs) {
	p.mu.Lock()
	queue := p.held
	p.held = nil
	p.mu.Unlock()

	if logs.LogRecordCount() > 0 {
		queue = append(queue, &heldBatch{logs: logs})
	}
	var again []*heldBatch
	for _, b := range queue {
		if !p.sendBatch(b) {
			again = append(again, b)
		}
	}
	if len(again) > 0 {
		p.mu.Lock()
		p.held = append(again, p.held...)
		p.mu.Unlock()
	}
}

// sendBatch reports whether the batch is done: passed on, or dropped.
func (p *logsProcessor) sendBatch(b *heldBatch) bool {
	err := p.nextConsumer.ConsumeLogs(context.Background(), b.logs)
	if err == nil {
		return true
	}
	records := int64(b.logs.LogRecordCount())
	b.failures++
	p.flushTel.failed.Add(context.Background(), records)
	if b.failures > maxFlushRetries {
		p.flushTel.dropped.Add(context.Background(), records)
		p.logger.Error("Dropped log entries after the retries of the flush failed",
			zap.Error(err), zap.Int64("records", records), zap.Int("failures", b.failures))
		return true
	}
	p.logger.Warn("Failed to flush stale log entries, will retry",
		zap.Error(err), zap.Int64("records", records), zap.Int("failures", b.failures))
	return false
}
