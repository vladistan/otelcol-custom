// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/processor/processortest"

	"github.com/vladistan/otelcol-custom/processor/resourceversionprocessor"
)

// The collector's telemetry resource takes service.version from
// BuildInfo.Version, so BuildInfo and the row stamp must share one variable.
func TestCollectorBuildInfoVersionEqualsTheRowStamp(t *testing.T) {
	for _, stamped := range []string{"9.9.9", "dev"} {
		t.Run(stamped, func(t *testing.T) {
			old := version
			version = stamped
			t.Cleanup(func() { version = old })

			info := collectorBuildInfo()
			assert.Equal(t, stamped, info.Version)

			factory := resourceversionprocessor.NewFactory()
			cfg := factory.CreateDefaultConfig()
			sink := new(consumertest.MetricsSink)
			p, err := factory.CreateMetrics(context.Background(), processortest.NewNopSettings(factory.Type()), cfg, sink)
			require.NoError(t, err)

			md := pmetric.NewMetrics()
			md.ResourceMetrics().AppendEmpty()
			require.NoError(t, p.ConsumeMetrics(context.Background(), md))

			attrs := sink.AllMetrics()[0].ResourceMetrics().At(0).Resource().Attributes()
			got, ok := attrs.Get("collector.edge.version")
			require.True(t, ok)
			assert.Equal(t, info.Version, got.Str())
		})
	}
}

func TestVersionDefaultsToDevWhenUnstamped(t *testing.T) {
	assert.Equal(t, "dev", version)
}
