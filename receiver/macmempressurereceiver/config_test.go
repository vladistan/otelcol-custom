// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package macmempressurereceiver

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

func TestFactoryAndConfig(t *testing.T) {
	f := NewFactory()
	assert.Equal(t, "macmempressure", f.Type().String())
	cfg := f.CreateDefaultConfig().(*Config)
	require.NoError(t, componenttest.CheckConfigStruct(cfg))
	require.NoError(t, cfg.Validate())
	assert.Equal(t, 60*time.Second, cfg.CollectionInterval)

	for name, interval := range map[string]time.Duration{
		"zero":     0,
		"negative": -time.Second,
		"too fast": time.Millisecond,
	} {
		bad := *cfg
		bad.CollectionInterval = interval
		assert.Error(t, bad.Validate(), name)
	}

	m, err := f.CreateMetrics(context.Background(), receivertest.NewNopSettings(f.Type()), cfg, consumertest.NewNop())
	require.NoError(t, err)
	assert.NotNil(t, m)
}
