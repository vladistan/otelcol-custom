// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package postgreslogprocessor

import (
	"context"
	"testing"

	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.uber.org/zap"
)

// consumeOne sends one record body through the processor and returns the record that reaches the next consumer.
func consumeOne(t *testing.T, body string) plog.LogRecord {
	t.Helper()
	var got plog.Logs
	next, err := consumer.NewLogs(func(_ context.Context, ld plog.Logs) error {
		got = ld
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg := &Config{ServiceName: "postgres", RewriteMessages: true, ExtractDetails: true, AdjustSeverity: true}
	p := newProcessor(zap.NewNop(), cfg, next)

	ld := plog.NewLogs()
	rl := ld.ResourceLogs().AppendEmpty()
	rl.Resource().Attributes().PutStr("service.name", "postgres")
	lr := rl.ScopeLogs().AppendEmpty().LogRecords().AppendEmpty()
	lr.Body().SetStr(body)
	if err := p.ConsumeLogs(context.Background(), ld); err != nil {
		t.Fatal(err)
	}
	return got.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(0)
}

func TestProcessorLeavesALineWithADebugWordAlone(t *testing.T) {
	bodies := []string{
		"2025-12-31 00:01:39.618 UTC [worker] DEBUG cache warm",
		"2025-12-31 00:01:39.618 UTC [1975] DEBUGGER attached to the process",
		"2025-12-31 00:01:39.618 UTC [1975] DEBUG9:  not a postgres level",
	}
	for _, body := range bodies {
		t.Run(body, func(t *testing.T) {
			lr := consumeOne(t, body)
			if lr.Body().Str() != body {
				t.Fatalf("body changed: %q", lr.Body().Str())
			}
			if lr.Attributes().Len() != 0 {
				t.Fatalf("attributes were added: %v", lr.Attributes().AsRaw())
			}
			if lr.SeverityNumber() != plog.SeverityNumberUnspecified || lr.SeverityText() != "" {
				t.Fatalf("severity changed: %v %q", lr.SeverityNumber(), lr.SeverityText())
			}
		})
	}
}

func TestProcessorStillParsesADebugLine(t *testing.T) {
	lr := consumeOne(t, "2025-12-31 00:01:39.618 UTC [1975] DEBUG1:  debug message")
	if v, ok := lr.Attributes().Get("process.pid"); !ok || v.Str() != "1975" {
		t.Fatalf("process.pid = %v", lr.Attributes().AsRaw())
	}
	if lr.SeverityText() != "DEBUG" {
		t.Fatalf("severity text = %q", lr.SeverityText())
	}
}
