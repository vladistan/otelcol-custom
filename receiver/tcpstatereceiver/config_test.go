// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package tcpstatereceiver

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/confmap"
)

func TestDefaultConfig_IntervalIs60Seconds(t *testing.T) {
	cfg, ok := NewFactory().CreateDefaultConfig().(*Config)

	require.True(t, ok)
	assert.Equal(t, 60*time.Second, cfg.CollectionInterval)
	assert.NoError(t, cfg.Validate())
}

func TestFactory_TypeIsTcpstate(t *testing.T) {
	assert.Equal(t, component.MustNewType("tcpstate"), NewFactory().Type())
}

func TestConfigValidate(t *testing.T) {
	cases := map[string]struct {
		interval time.Duration
		wantErr  bool
	}{
		"60s":      {interval: 60 * time.Second},
		"1s":       {interval: time.Second},
		"zero":     {interval: 0, wantErr: true},
		"negative": {interval: -time.Second, wantErr: true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			err := (&Config{CollectionInterval: tc.interval}).Validate()

			assert.Equal(t, tc.wantErr, err != nil)
		})
	}
}

func TestConfigUnmarshal_IntervalOption(t *testing.T) {
	cfg := NewFactory().CreateDefaultConfig()

	err := confmap.NewFromStringMap(map[string]any{"collection_interval": "30s"}).Unmarshal(cfg)

	require.NoError(t, err)
	assert.Equal(t, 30*time.Second, cfg.(*Config).CollectionInterval)
}

func TestConfigUnmarshal_UnknownOptionIsRejected(t *testing.T) {
	cfg := NewFactory().CreateDefaultConfig()

	err := confmap.NewFromStringMap(map[string]any{"proc_path": "/proc"}).Unmarshal(cfg)

	assert.Error(t, err)
}
