// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package thresholdprocessor

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/confmap"
	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.opentelemetry.io/collector/pipeline"
	"go.opentelemetry.io/collector/processor/processortest"
)

func TestFactory_TypeIsThreshold(t *testing.T) {
	assert.Equal(t, "threshold", NewFactory().Type().String())
}

func TestFactory_DefaultConfigIsValidAndEmpty(t *testing.T) {
	cfg, ok := NewFactory().CreateDefaultConfig().(*Config)
	require.True(t, ok)

	assert.NoError(t, cfg.Validate())
	assert.Empty(t, cfg.Thresholds)
	assert.False(t, cfg.DropCgroupPressure)
}

func TestFactory_OnlyMetricsAreSupported(t *testing.T) {
	f := NewFactory()
	set := processortest.NewNopSettings(f.Type())

	_, err := f.CreateMetrics(context.Background(), set, f.CreateDefaultConfig(), consumertest.NewNop())
	assert.NoError(t, err)
	_, err = f.CreateLogs(context.Background(), set, f.CreateDefaultConfig(), consumertest.NewNop())
	assert.True(t, errors.Is(err, pipeline.ErrSignalNotSupported))
	_, err = f.CreateTraces(context.Background(), set, f.CreateDefaultConfig(), consumertest.NewNop())
	assert.True(t, errors.Is(err, pipeline.ErrSignalNotSupported))
}

func TestFactory_ConfigFromMap(t *testing.T) {
	cfg := NewFactory().CreateDefaultConfig()

	err := confmap.NewFromStringMap(map[string]any{
		"thresholds":           map[string]any{"process.uptime": 1800},
		"drop_cgroup_pressure": true,
	}).Unmarshal(cfg)

	require.NoError(t, err)
	assert.Equal(t, map[string]float64{"process.uptime": 1800}, cfg.(*Config).Thresholds)
	assert.True(t, cfg.(*Config).DropCgroupPressure)
}

func TestFactory_BadConfigFailsCreate(t *testing.T) {
	f := NewFactory()

	_, err := f.CreateMetrics(context.Background(), processortest.NewNopSettings(f.Type()),
		&Config{Thresholds: map[string]float64{"x": -1}}, consumertest.NewNop())

	assert.Error(t, err)
}

func TestProcessor_CapabilitiesMutate(t *testing.T) {
	f := NewFactory()
	p, err := f.CreateMetrics(context.Background(), processortest.NewNopSettings(f.Type()), f.CreateDefaultConfig(), consumertest.NewNop())
	require.NoError(t, err)

	assert.True(t, p.Capabilities().MutatesData)
}
