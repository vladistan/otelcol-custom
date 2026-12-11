// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package tcpstatereceiver

import (
	"errors"
	"time"

	"go.opentelemetry.io/collector/component"
)

// Config holds the scrape interval; Validate rejects an interval that is not positive.
type Config struct {
	CollectionInterval time.Duration `mapstructure:"collection_interval"`
}

var _ component.Config = (*Config)(nil)

// Validate returns the first setting that is out of range.
func (cfg *Config) Validate() error {
	if cfg.CollectionInterval <= 0 {
		return errors.New("collection_interval must be positive")
	}
	return nil
}
