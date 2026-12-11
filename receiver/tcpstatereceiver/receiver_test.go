// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package tcpstatereceiver

import (
	"context"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.opentelemetry.io/collector/receiver/receivertest"
)

// TestReceiver_RealHostSendsMetrics starts the receiver on the platform source and reads this host's
// own TCP table. It runs on Linux and macOS, the two platforms the receiver supports.
func TestReceiver_RealHostSendsMetrics(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skipf("no TCP table reader on %s", runtime.GOOS)
	}
	sink := new(consumertest.MetricsSink)
	cfg := NewFactory().CreateDefaultConfig().(*Config)
	rcv, err := NewFactory().CreateMetrics(context.Background(), receivertest.NewNopSettings(NewFactory().Type()), cfg, sink)
	require.NoError(t, err)

	require.NoError(t, rcv.Start(context.Background(), componenttest.NewNopHost()))
	defer func() { assert.NoError(t, rcv.Shutdown(context.Background())) }()

	require.Eventually(t, func() bool { return sink.DataPointCount() > 0 }, 10*time.Second, 20*time.Millisecond)
	md := sink.AllMetrics()[0]
	got := connections(t, md)
	assert.Contains(t, got, "established")
	assert.Contains(t, got, "listen")
	assert.Positive(t, scalar(t, md, "system.network.tcp.ephemeral.range"))
	assert.GreaterOrEqual(t, scalar(t, md, "system.network.tcp.ephemeral.in_use"), int64(0))
}

func TestReceiver_ShutdownBeforeStartIsSafe(t *testing.T) {
	sink := new(consumertest.MetricsSink)
	cfg := NewFactory().CreateDefaultConfig().(*Config)
	rcv, err := NewFactory().CreateMetrics(context.Background(), receivertest.NewNopSettings(NewFactory().Type()), cfg, sink)
	require.NoError(t, err)

	assert.NoError(t, rcv.Shutdown(context.Background()))
}
