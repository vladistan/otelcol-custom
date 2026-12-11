// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package macbootreceiver

import "go.opentelemetry.io/collector/component"

// Config has no settings.
type Config struct{}

var _ component.Config = (*Config)(nil)

// Validate accepts every configuration.
func (*Config) Validate() error { return nil }
