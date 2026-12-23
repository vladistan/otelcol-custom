// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package hostaliasprocessor

import (
	"errors"

	"go.opentelemetry.io/collector/component"
)

// Config names the table file.
type Config struct {
	// Table is the path of a YAML list of rows with host, display_name and an optional host.class.
	Table string `mapstructure:"table"`
}

var _ component.Config = (*Config)(nil)

// Validate reads the table so a missing file, an empty key or a repeated key fails at config load.
func (cfg *Config) Validate() error {
	if cfg.Table == "" {
		return errors.New("table must be set to the path of the host alias file")
	}
	_, err := loadTable(cfg.Table)
	return err
}
