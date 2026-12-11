// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package ippreceiver

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func firstResource(t *testing.T, cfg *Config) map[string]any {
	t.Helper()
	sink := startReceiver(t, cfg, nil)
	require.Eventually(t, func() bool { return len(sink.AllMetrics()) >= 1 }, wait, 10*time.Millisecond)
	return sink.AllMetrics()[0].ResourceMetrics().At(0).Resource().Attributes().AsRaw()
}

func TestIdentityOptionsOverwriteBothResourceAttributes(t *testing.T) {
	f := newFakePrinter(t, healthyAttrs()...)
	cfg := fastConfig(Printer{Name: "lab-a", Endpoint: f.endpoint()})
	cfg.ServiceName = "printer-service"
	cfg.HostName = "static-host"

	attrs := firstResource(t, cfg)

	assert.Equal(t, "printer-service", attrs["service.name"])
	assert.Equal(t, "static-host", attrs["host.name"])
}

func TestIdentityOptionsAlsoApplyToAFailedPoll(t *testing.T) {
	cfg := fastConfig(Printer{Name: "lab-a", Endpoint: "ipp://127.0.0.1:1/ipp/print"})
	cfg.HostName = "static-host"

	attrs := firstResource(t, cfg)

	assert.Equal(t, "static-host", attrs["host.name"])
}

func TestIdentityOptionsUnsetChangeNothing(t *testing.T) {
	f := newFakePrinter(t, healthyAttrs()...)
	sink := startReceiver(t, fastConfig(Printer{Name: "lab-a", Endpoint: f.endpoint()}), nil)
	require.Eventually(t, func() bool { return len(sink.AllMetrics()) >= 1 }, wait, 10*time.Millisecond)

	attrs := sink.AllMetrics()[0].ResourceMetrics().At(0).Resource().Attributes()
	_, hasService := attrs.Get("service.name")
	_, hasHost := attrs.Get("host.name")
	assert.False(t, hasService)
	assert.False(t, hasHost)
}
