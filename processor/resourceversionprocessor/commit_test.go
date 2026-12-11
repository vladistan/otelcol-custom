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

// withCommit sets the build commit for one test and restores it afterwards.
func withCommit(t *testing.T, commit string) {
	t.Helper()
	old := collectorCommit
	SetCollectorCommit(commit)
	t.Cleanup(func() { collectorCommit = old })
}

func commitOf(attrs pcommon.Map, role string) (string, bool) {
	v, ok := attrs.Get("collector." + role + ".commit")
	return v.Str(), ok
}

func TestCommit_BuildWithTheLdflagWritesTheCommitNextToTheVersion(t *testing.T) {
	withCommit(t, "8bf088ca")
	sink := new(consumertest.MetricsSink)
	p := newMetricsProcessor(&Config{Role: "gateway"}, sink)
	md := pmetric.NewMetrics()
	md.ResourceMetrics().AppendEmpty().Resource().Attributes().PutStr("host.name", "web01")

	if err := p.ConsumeMetrics(context.Background(), md); err != nil {
		t.Fatal(err)
	}

	attrs := sink.AllMetrics()[0].ResourceMetrics().At(0).Resource().Attributes()
	if got, ok := commitOf(attrs, "gateway"); !ok || got != "8bf088ca" {
		t.Errorf("collector.gateway.commit = %q (present %v), want 8bf088ca", got, ok)
	}
	if _, ok := attrs.Get("collector.gateway.version"); !ok {
		t.Error("the version attribute is gone")
	}
}

func TestCommit_UnknownOrEmptyCommitWritesNothing(t *testing.T) {
	for _, commit := range []string{"", "unknown"} {
		withCommit(t, commit)
		sink := new(consumertest.LogsSink)
		p := newLogsProcessor(&Config{Role: "edge"}, sink)
		ld := plog.NewLogs()
		ld.ResourceLogs().AppendEmpty()

		if err := p.ConsumeLogs(context.Background(), ld); err != nil {
			t.Fatal(err)
		}

		attrs := sink.AllLogs()[0].ResourceLogs().At(0).Resource().Attributes()
		if _, ok := commitOf(attrs, "edge"); ok {
			t.Errorf("commit %q wrote an attribute", commit)
		}
		if _, ok := attrs.Get("collector.edge.version"); !ok {
			t.Errorf("commit %q: the version attribute is missing", commit)
		}
	}
}

func TestCommit_TheAttributeNameFollowsTheRole(t *testing.T) {
	withCommit(t, "abc1234")
	sink := new(consumertest.TracesSink)
	p := newTracesProcessor(&Config{Role: "scrape"}, sink)
	td := ptrace.NewTraces()
	td.ResourceSpans().AppendEmpty()

	if err := p.ConsumeTraces(context.Background(), td); err != nil {
		t.Fatal(err)
	}

	attrs := sink.AllTraces()[0].ResourceSpans().At(0).Resource().Attributes()
	if got, ok := commitOf(attrs, "scrape"); !ok || got != "abc1234" {
		t.Errorf("collector.scrape.commit = %q (present %v)", got, ok)
	}
	if _, ok := commitOf(attrs, "edge"); ok {
		t.Error("an attribute for another role appeared")
	}
}

func TestCommit_OverwritesACommitTheResourceAlreadyHas(t *testing.T) {
	withCommit(t, "newer01")
	sink := new(consumertest.MetricsSink)
	p := newMetricsProcessor(&Config{Role: "edge"}, sink)
	md := pmetric.NewMetrics()
	md.ResourceMetrics().AppendEmpty().Resource().Attributes().PutStr("collector.edge.commit", "stale")

	if err := p.ConsumeMetrics(context.Background(), md); err != nil {
		t.Fatal(err)
	}

	attrs := sink.AllMetrics()[0].ResourceMetrics().At(0).Resource().Attributes()
	if got, _ := commitOf(attrs, "edge"); got != "newer01" {
		t.Errorf("commit = %q, want newer01", got)
	}
}
