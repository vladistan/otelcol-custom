// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package identityprocessor

import (
	"errors"

	"go.opentelemetry.io/collector/component"
)

// Config names the table file and the receiver whose data this instance handles.
type Config struct {
	// TableFile is a YAML list of rows with receiver_id, service_name and host_name, read once at start.
	TableFile string `mapstructure:"table_file"`
	// ReceiverID is the id of the one snmp receiver that feeds this instance's pipeline.
	ReceiverID string `mapstructure:"receiver_id"`
}

var _ component.Config = (*Config)(nil)

// Validate requires both options.
func (cfg *Config) Validate() error {
	var errs []error
	if cfg.TableFile == "" {
		errs = append(errs, errors.New("table_file must be set"))
	}
	if cfg.ReceiverID == "" {
		errs = append(errs, errors.New("receiver_id must be set"))
	}
	return errors.Join(errs...)
}
