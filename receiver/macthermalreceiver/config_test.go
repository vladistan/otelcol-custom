// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// cspell:ignore xcpm

package macthermalreceiver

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

func TestFactoryAndConfig_DefaultsToFifteenSecondsAndTheXcpmSysctl(t *testing.T) {
	factory := NewFactory()
	assert.Equal(t, "macthermal", factory.Type().String())
	cfg := factory.CreateDefaultConfig().(*Config)
	require.NoError(t, componenttest.CheckConfigStruct(cfg))
	require.NoError(t, cfg.Validate())
	assert.Equal(t, 15*time.Second, cfg.CollectionInterval)
	assert.Equal(t, "machdep.xcpm.cpu_thermal_level", cfg.ThermalLevelSysctl)

	created, err := factory.CreateMetrics(context.Background(), receivertest.NewNopSettings(factory.Type()), cfg, consumertest.NewNop())
	require.NoError(t, err)
	assert.NotNil(t, created)
}

func TestConfigValidate_RejectsAnIntervalUnderASecondAndAnEmptySysctl(t *testing.T) {
	good := NewFactory().CreateDefaultConfig().(*Config)
	for name, mutate := range map[string]func(*Config){
		"zero interval":     func(c *Config) { c.CollectionInterval = 0 },
		"negative interval": func(c *Config) { c.CollectionInterval = -time.Second },
		"too fast":          func(c *Config) { c.CollectionInterval = time.Millisecond },
		"empty sysctl":      func(c *Config) { c.ThermalLevelSysctl = "" },
	} {
		t.Run(name, func(t *testing.T) {
			bad := *good
			mutate(&bad)
			assert.Error(t, bad.Validate())
		})
	}
}

func TestScrape_ConfiguredSysctlName_IsTheOneRead(t *testing.T) {
	fx := newFixture(t, nil)
	fx.receiver.config.ThermalLevelSysctl = "kern.example_thermal_level"
	fx.sysctl.value = 2

	got := points(t, fx.receiver.scrape(time.Unix(1700000000, 0)), metricThermalLevel)

	assert.Equal(t, []string{"kern.example_thermal_level"}, fx.sysctl.asked)
	require.Len(t, got, 1)
	assert.EqualValues(t, 2, got[0].IntValue())
}
