// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package heartbeatreceiver

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.opentelemetry.io/collector/receiver/receivertest"
)

func TestDefaultConfigIs60Seconds(t *testing.T) {
	f := NewFactory()
	assert.Equal(t, "heartbeat", f.Type().String())
	cfg := f.CreateDefaultConfig().(*Config)
	require.NoError(t, componenttest.CheckConfigStruct(cfg))
	assert.Equal(t, 60*time.Second, cfg.CollectionInterval)
}

func TestValidate(t *testing.T) {
	cfg := NewFactory().CreateDefaultConfig().(*Config)
	require.NoError(t, cfg.Validate())

	for name, tc := range map[string]struct {
		interval time.Duration
		msg      string
	}{
		"zero":     {0, "collection_interval must be positive"},
		"negative": {-time.Second, "collection_interval must be positive"},
		"too fast": {time.Millisecond, "collection_interval must be at least 1 second"},
	} {
		bad := *cfg
		bad.CollectionInterval = tc.interval
		assert.EqualError(t, bad.Validate(), tc.msg, name)
	}
	ok := *cfg
	ok.CollectionInterval = time.Second
	assert.NoError(t, ok.Validate())
}

func TestFactoryCreatesMetricsReceiver(t *testing.T) {
	f := NewFactory()
	m, err := f.CreateMetrics(context.Background(), receivertest.NewNopSettings(f.Type()), f.CreateDefaultConfig(), consumertest.NewNop())
	require.NoError(t, err)
	assert.NotNil(t, m)
}
