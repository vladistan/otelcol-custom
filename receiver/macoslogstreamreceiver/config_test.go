// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// cspell:ignore macos
package macoslogstreamreceiver

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component"
)

func TestDefaultConfig_KeepsFaultsErrorsAndTheCrashReporter(t *testing.T) {
	cfg := NewFactory().CreateDefaultConfig().(*Config)

	assert.Equal(t, "messageType == 'fault' OR messageType == 'error' OR subsystem == 'com.apple.CrashReporter' OR process == 'ReportCrash'", cfg.Predicate)
	assert.Equal(t, time.Hour, cfg.MaxLogAge)
	assert.Equal(t, 1<<20, cfg.MaxLineBytes)
	assert.Equal(t, time.Second, cfg.RestartMinDelay)
	assert.Equal(t, time.Minute, cfg.RestartMaxDelay)
	assert.Equal(t, 5*time.Second, cfg.SaveInterval)
	assert.Equal(t, 2048, cfg.MaxSavedKeys)
	assert.Nil(t, cfg.StorageID)
	require.NoError(t, cfg.Validate())
	assert.Equal(t, component.MustNewType("macos_log_stream"), NewFactory().Type())
}

func TestValidate_RejectsBadValues(t *testing.T) {
	for name, change := range map[string]func(*Config){
		"predicate":         func(c *Config) { c.Predicate = " " },
		"max_log_age":       func(c *Config) { c.MaxLogAge = -time.Second },
		"max_line_bytes":    func(c *Config) { c.MaxLineBytes = 100 },
		"restart_min_delay": func(c *Config) { c.RestartMinDelay = 0 },
		"restart_max_delay": func(c *Config) { c.RestartMaxDelay = time.Millisecond },
		"save_interval":     func(c *Config) { c.SaveInterval = 900 * time.Millisecond },
		"save_interval ":    func(c *Config) { c.SaveInterval = 61 * time.Second },
		"max_saved_keys":    func(c *Config) { c.MaxSavedKeys = 0 },
		"max_saved_keys ":   func(c *Config) { c.MaxSavedKeys = maxKeys + 1 },
	} {
		cfg := NewFactory().CreateDefaultConfig().(*Config)
		change(cfg)
		assert.ErrorContains(t, cfg.Validate(), name)
	}
}

func TestValidate_AcceptsNoBackfill(t *testing.T) {
	cfg := NewFactory().CreateDefaultConfig().(*Config)
	cfg.MaxLogAge = 0

	assert.NoError(t, cfg.Validate())
}

func TestValidate_AcceptsTheEdgesOfTheSaveInterval(t *testing.T) {
	for _, interval := range []time.Duration{time.Second, time.Minute} {
		cfg := NewFactory().CreateDefaultConfig().(*Config)
		cfg.SaveInterval = interval

		assert.NoError(t, cfg.Validate(), interval)
	}
}
