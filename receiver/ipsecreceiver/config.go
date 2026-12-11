// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package ipsecreceiver

import (
	"errors"
	"time"

	"go.opentelemetry.io/collector/component"
)

// Config holds the receiver settings.
type Config struct {
	CollectionInterval time.Duration `mapstructure:"collection_interval"`
	// ViciSocket is the charon vici Unix socket.
	ViciSocket string `mapstructure:"vici_socket"`
	// Fallback runs `<ipsec_command> statusall` when the socket cannot be opened.
	Fallback     bool   `mapstructure:"fallback"`
	IpsecCommand string `mapstructure:"ipsec_command"`
	// Timeout bounds one vici exchange and one command run.
	Timeout time.Duration `mapstructure:"timeout"`
}

var _ component.Config = (*Config)(nil)

// Validate rejects settings that cannot work.
func (cfg *Config) Validate() error {
	if cfg.CollectionInterval <= 0 {
		return errors.New("collection_interval must be positive")
	}
	if cfg.Timeout <= 0 {
		return errors.New("timeout must be positive")
	}
	if cfg.ViciSocket == "" {
		return errors.New("vici_socket must be set")
	}
	if cfg.Fallback && cfg.IpsecCommand == "" {
		return errors.New("ipsec_command must be set when fallback is on")
	}
	return nil
}
