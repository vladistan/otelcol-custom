// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// cspell:ignore xcpm

package macthermalreceiver

import (
	"errors"
	"time"

	"go.opentelemetry.io/collector/component"
)

// Config sets the scrape interval and the sysctl that holds the thermal level.
type Config struct {
	CollectionInterval time.Duration `mapstructure:"collection_interval"`
	// ThermalLevelSysctl defaults to machdep.xcpm.cpu_thermal_level; kern.cpu_thermal_level is absent on Intel Macs.
	ThermalLevelSysctl string `mapstructure:"thermal_level_sysctl"`
}

var _ component.Config = (*Config)(nil)

// Validate rejects an interval the SMC reads cannot follow and an empty sysctl name.
func (cfg *Config) Validate() error {
	if cfg.CollectionInterval < time.Second {
		return errors.New("collection_interval must be at least 1 second")
	}
	if cfg.ThermalLevelSysctl == "" {
		return errors.New("thermal_level_sysctl must not be empty")
	}
	return nil
}
