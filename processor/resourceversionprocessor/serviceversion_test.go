// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package resourceversionprocessor

import (
	"context"
	"testing"

	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/pdata/ptrace"
)

func withVersion(t *testing.T, version string) {
	t.Helper()
	old := collectorVersion
	SetCollectorVersion(version)
	t.Cleanup(func() { collectorVersion = old })
}

// checkServiceVersion asserts the row carries the collector version under
// collector.edge.version and the source service.version only when seeded.
func checkServiceVersion(t *testing.T, attrs pcommon.Map, source string) {
	t.Helper()
	if v, _ := attrs.Get("collector.edge.version"); v.Str() != "9.9.9" {
		t.Errorf("collector.edge.version = %q, want 9.9.9", v.Str())
	}
	v, ok := attrs.Get("service.version")
	if source == "" {
		if ok {
			t.Errorf("service.version = %q, want none", v.Str())
		}
		return
	}
	if v.Str() != source {
		t.Errorf("service.version = %q, want %q", v.Str(), source)
	}
}

func TestServiceVersion_LogMetricAndTraceKeepOrOmitTheSourceValue(t *testing.T) {
	withVersion(t, "9.9.9")
	cfg := &Config{Role: "edge"}
	for _, source := range []string{"", "1.2.3"} {
		seed := func(attrs pcommon.Map) {
			attrs.PutStr("host.name", "web01")
			if source != "" {
				attrs.PutStr("service.version", source)
			}
		}

		ls := new(consumertest.LogsSink)
		ld := plog.NewLogs()
		seed(ld.ResourceLogs().AppendEmpty().Resource().Attributes())
		if err := newLogsProcessor(cfg, ls).ConsumeLogs(context.Background(), ld); err != nil {
			t.Fatal(err)
		}
		checkServiceVersion(t, ls.AllLogs()[0].ResourceLogs().At(0).Resource().Attributes(), source)

		ms := new(consumertest.MetricsSink)
		md := pmetric.NewMetrics()
		seed(md.ResourceMetrics().AppendEmpty().Resource().Attributes())
		if err := newMetricsProcessor(cfg, ms).ConsumeMetrics(context.Background(), md); err != nil {
			t.Fatal(err)
		}
		checkServiceVersion(t, ms.AllMetrics()[0].ResourceMetrics().At(0).Resource().Attributes(), source)

		ts := new(consumertest.TracesSink)
		td := ptrace.NewTraces()
		seed(td.ResourceSpans().AppendEmpty().Resource().Attributes())
		if err := newTracesProcessor(cfg, ts).ConsumeTraces(context.Background(), td); err != nil {
			t.Fatal(err)
		}
		checkServiceVersion(t, ts.AllTraces()[0].ResourceSpans().At(0).Resource().Attributes(), source)
	}
}
