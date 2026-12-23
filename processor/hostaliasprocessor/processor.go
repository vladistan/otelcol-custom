// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// Package hostaliasprocessor sets host.display_name and an optional host.class on metrics from a table keyed on host.name.
package hostaliasprocessor

import (
	"context"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/pdata/ptrace"

	"github.com/vladistan/otelcol-custom/shape/lookup"
)

type aliasRow struct {
	Host        string `yaml:"host"`
	DisplayName string `yaml:"display_name"`
	HostClass   string `yaml:"host.class"`
}

// applyRow writes the row onto the resource attributes.
func applyRow(attrs pcommon.Map, row aliasRow) {
	setDisplayName(attrs, row)
	if row.HostClass != "" {
		attrs.PutStr("host.class", row.HostClass)
	}
}

// setDisplayName writes host.display_name only for a row that has a display_name,
// so a row with only host.class leaves an existing value alone.
func setDisplayName(attrs pcommon.Map, row aliasRow) {
	if row.DisplayName != "" {
		attrs.PutStr("host.display_name", row.DisplayName)
	}
}

func loadTable(path string) (*lookup.Table[aliasRow], error) {
	return lookup.Load(path, func(r aliasRow) string { return r.Host }, false)
}

type lifecycle struct{}

func (lifecycle) Start(context.Context, component.Host) error { return nil }
func (lifecycle) Shutdown(context.Context) error              { return nil }

type metricsProcessor struct {
	lifecycle
	table *lookup.Table[aliasRow]
	next  consumer.Metrics
}

func (*metricsProcessor) Capabilities() consumer.Capabilities {
	return consumer.Capabilities{MutatesData: true}
}

// ConsumeMetrics sets host.display_name, and host.class where the row has one, on each resource whose host.name has a row.
func (p *metricsProcessor) ConsumeMetrics(ctx context.Context, md pmetric.Metrics) error {
	if p.table.Len() > 0 {
		rms := md.ResourceMetrics()
		for i := 0; i < rms.Len(); i++ {
			attrs := rms.At(i).Resource().Attributes()
			host, ok := attrs.Get("host.name")
			if !ok {
				continue
			}
			if row, found := p.table.Get(host.Str()); found {
				applyRow(attrs, row)
			}
		}
	}
	return p.next.ConsumeMetrics(ctx, md)
}

type passLogs struct {
	lifecycle
	next consumer.Logs
}

func (*passLogs) Capabilities() consumer.Capabilities { return consumer.Capabilities{} }
func (p *passLogs) ConsumeLogs(ctx context.Context, ld plog.Logs) error {
	return p.next.ConsumeLogs(ctx, ld)
}

type passTraces struct {
	lifecycle
	next consumer.Traces
}

func (*passTraces) Capabilities() consumer.Capabilities { return consumer.Capabilities{} }
func (p *passTraces) ConsumeTraces(ctx context.Context, td ptrace.Traces) error {
	return p.next.ConsumeTraces(ctx, td)
}
