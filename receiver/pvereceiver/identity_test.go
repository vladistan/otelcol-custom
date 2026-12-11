// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package pvereceiver

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/consumer/consumertest"
)

func runBoth(t *testing.T, mutate func(*Config)) (*consumertest.MetricsSink, *consumertest.LogsSink) {
	t.Helper()
	f := resourcesFake(t)
	for p, rt := range guestsFake(t).routes {
		f.routes[p] = rt
	}
	set, _ := settingsWithLogs()
	cfg := bothEnabled(f)
	mutate(cfg)
	metrics, logs := new(consumertest.MetricsSink), new(consumertest.LogsSink)
	r, err := newReceiver(set, cfg)
	require.NoError(t, err)
	r.setMetrics(metrics)
	r.setLogs(logs)
	r.scrapeResourcesOnce(context.Background())
	r.sweepGuestsOnce(context.Background())
	require.NotZero(t, metrics.DataPointCount())
	require.NotZero(t, logs.LogRecordCount())
	return metrics, logs
}

func TestIdentityOptionsOverwriteMetricAndLogResources(t *testing.T) {
	metrics, logs := runBoth(t, func(c *Config) {
		c.ServiceName = "pve-service"
		c.HostName = "static-host"
	})

	for _, md := range metrics.AllMetrics() {
		for i := 0; i < md.ResourceMetrics().Len(); i++ {
			attrs := md.ResourceMetrics().At(i).Resource().Attributes().AsRaw()
			assert.Equal(t, "pve-service", attrs["service.name"])
			assert.Equal(t, "static-host", attrs["host.name"])
		}
	}
	for _, ld := range logs.AllLogs() {
		for i := 0; i < ld.ResourceLogs().Len(); i++ {
			attrs := ld.ResourceLogs().At(i).Resource().Attributes().AsRaw()
			assert.Equal(t, "pve-service", attrs["service.name"])
			assert.Equal(t, "static-host", attrs["host.name"])
		}
	}
}

func TestIdentityOptionsUnsetChangeNothing(t *testing.T) {
	metrics, logs := runBoth(t, func(*Config) {})

	for _, md := range metrics.AllMetrics() {
		attrs := md.ResourceMetrics().At(0).Resource().Attributes()
		_, s := attrs.Get("service.name")
		_, h := attrs.Get("host.name")
		assert.False(t, s || h)
	}
	for _, ld := range logs.AllLogs() {
		attrs := ld.ResourceLogs().At(0).Resource().Attributes()
		_, s := attrs.Get("service.name")
		_, h := attrs.Get("host.name")
		assert.False(t, s || h)
	}
}
