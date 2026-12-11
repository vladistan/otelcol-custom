// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package identityprocessor

import (
	"context"
	"fmt"

	"github.com/vladistan/otelcol-custom/shape/lookup"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/pdata/pmetric"
)

// Row is one line of the table file. An empty name is not written.
type Row struct {
	ReceiverID  string `yaml:"receiver_id"`
	ServiceName string `yaml:"service_name"`
	HostName    string `yaml:"host_name"`
}

type identityProcessor struct {
	cfg  *Config
	next consumer.Metrics
	row  Row
	ok   bool
}

// Start reads the table and keeps the row of this instance's receiver id, if there is one.
func (p *identityProcessor) Start(context.Context, component.Host) error {
	t, err := lookup.Load(p.cfg.TableFile, func(r Row) string { return r.ReceiverID }, false)
	if err != nil {
		return fmt.Errorf("identity: %w", err)
	}
	p.row, p.ok = t.Get(p.cfg.ReceiverID)
	return nil
}

func (p *identityProcessor) Shutdown(context.Context) error { return nil }

func (p *identityProcessor) Capabilities() consumer.Capabilities {
	return consumer.Capabilities{MutatesData: p.ok}
}

// ConsumeMetrics overwrites service.name and host.name on every resource when the id has a row.
func (p *identityProcessor) ConsumeMetrics(ctx context.Context, md pmetric.Metrics) error {
	if p.ok {
		for i := 0; i < md.ResourceMetrics().Len(); i++ {
			attrs := md.ResourceMetrics().At(i).Resource().Attributes()
			if p.row.ServiceName != "" {
				attrs.PutStr("service.name", p.row.ServiceName)
			}
			if p.row.HostName != "" {
				attrs.PutStr("host.name", p.row.HostName)
			}
		}
	}
	return p.next.ConsumeMetrics(ctx, md)
}
