// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package heartbeatreceiver

import (
	"errors"
	"time"

	"go.opentelemetry.io/collector/component"
)

// Config holds the receiver settings.
type Config struct {
	CollectionInterval time.Duration `mapstructure:"collection_interval"`
}

var _ component.Config = (*Config)(nil)

// Validate rejects an interval that is not positive or is under one second.
func (cfg *Config) Validate() error {
	if cfg.CollectionInterval <= 0 {
		return errors.New("collection_interval must be positive")
	}
	if cfg.CollectionInterval < time.Second {
		return errors.New("collection_interval must be at least 1 second")
	}
	return nil
}
