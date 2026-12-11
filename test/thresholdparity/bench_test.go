// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package thresholdparity

import (
	"context"
	"testing"

	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/processor/processortest"

	"github.com/vladistan/otelcol-custom/processor/thresholdprocessor"
	"github.com/vladistan/otelcol-custom/test/ottlparity"
)

// benchStream feeds the captured process stream, copied for each run, to the consumer. The copy is
// part of every figure; BenchmarkCopyOnly gives it alone.
func benchStream(b *testing.B, c consumer.Metrics) {
	in := capture(false)
	b.ReportAllocs()
	b.ReportMetric(float64(in.DataPointCount()), "points/op")
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		cp := pmetric.NewMetrics()
		in.CopyTo(cp)
		if err := c.ConsumeMetrics(context.Background(), cp); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkComponent(b *testing.B) {
	f := thresholdprocessor.NewFactory()
	p, err := f.CreateMetrics(context.Background(), processortest.NewNopSettings(f.Type()),
		&thresholdprocessor.Config{Thresholds: linuxTable}, consumertest.NewNop())
	if err != nil {
		b.Fatal(err)
	}
	benchStream(b, p)
}

func BenchmarkOTTLFilter(b *testing.B) {
	c, err := ottlparity.OTTLFilterMetricsConsumer(linuxConds...)
	if err != nil {
		b.Fatal(err)
	}
	benchStream(b, c)
}

func BenchmarkCopyOnly(b *testing.B) {
	benchStream(b, consumertest.NewNop())
}
