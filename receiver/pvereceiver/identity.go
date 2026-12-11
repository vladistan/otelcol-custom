// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package pvereceiver

import (
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/pmetric"
)

// Identity holds the optional static resource attributes. An empty value leaves the data unchanged.
type Identity struct {
	// ServiceName is written to the resource attribute service.name, replacing any value.
	ServiceName string `mapstructure:"service_name"`
	// HostName is written to the resource attribute host.name, replacing any value.
	HostName string `mapstructure:"host_name"`
}

func (id Identity) apply(res pcommon.Resource) {
	if id.ServiceName != "" {
		res.Attributes().PutStr("service.name", id.ServiceName)
	}
	if id.HostName != "" {
		res.Attributes().PutStr("host.name", id.HostName)
	}
}

func (id Identity) applyMetrics(md pmetric.Metrics) {
	for i := 0; i < md.ResourceMetrics().Len(); i++ {
		id.apply(md.ResourceMetrics().At(i).Resource())
	}
}

func (id Identity) applyLogs(ld plog.Logs) {
	for i := 0; i < ld.ResourceLogs().Len(); i++ {
		id.apply(ld.ResourceLogs().At(i).Resource())
	}
}
