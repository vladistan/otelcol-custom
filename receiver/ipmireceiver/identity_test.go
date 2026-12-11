// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package ipmireceiver

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/consumer/consumertest"
)

func scrapeOnce(t *testing.T, cfg *Config) *consumertest.MetricsSink {
	t.Helper()
	board := labBoard(newClock(), 1, 0, 0)
	sink := new(consumertest.MetricsSink)
	set, _ := settingsWithLogs()
	r := newReceiver(set, cfg, sink, board.dial)
	r.offset = func(string, time.Duration) time.Duration { return 0 }
	require.NoError(t, r.Start(context.Background(), componenttest.NewNopHost()))
	require.Eventually(t, func() bool { return len(sink.AllMetrics()) >= 1 }, 5*time.Second, 20*time.Millisecond)
	require.NoError(t, r.Shutdown(context.Background()))
	return sink
}

func TestIdentityOptionsOverwriteBothResourceAttributes(t *testing.T) {
	cfg := fastConfig("a")
	cfg.ServiceName = "bmc-service"
	cfg.HostName = "static-host"

	sink := scrapeOnce(t, cfg)

	for _, md := range sink.AllMetrics() {
		for i := 0; i < md.ResourceMetrics().Len(); i++ {
			attrs := md.ResourceMetrics().At(i).Resource().Attributes()
			svc, _ := attrs.Get("service.name")
			host, _ := attrs.Get("host.name")
			assert.Equal(t, "bmc-service", svc.Str())
			assert.Equal(t, "static-host", host.Str())
		}
	}
}

func TestIdentityOptionsUnsetChangeNothing(t *testing.T) {
	sink := scrapeOnce(t, fastConfig("a"))

	attrs := sink.AllMetrics()[0].ResourceMetrics().At(0).Resource().Attributes()
	host, _ := attrs.Get("host.name")
	assert.Equal(t, "a", host.Str())
	_, hasService := attrs.Get("service.name")
	assert.False(t, hasService)
}
