// Copyright 2026 V-Lad
// SPDX-License-Identifier: Apache-2.0

// cspell:ignore macos

package macoslogstreamreceiver

import (
	"errors"
	"strings"
	"time"

	"go.opentelemetry.io/collector/component"
)

const minLineBytes = 1024

// Config sets what the log command reads and how a lost child is replaced.
type Config struct {
	Predicate string `mapstructure:"predicate"`
	// MaxLogAge limits how far back a backfill reads; 0 turns the backfill off.
	MaxLogAge       time.Duration `mapstructure:"max_log_age"`
	MaxLineBytes    int           `mapstructure:"max_line_bytes"`
	RestartMinDelay time.Duration `mapstructure:"restart_min_delay"`
	RestartMaxDelay time.Duration `mapstructure:"restart_max_delay"`
	// StorageID names the storage extension that keeps the time of the last event across restarts.
	StorageID *component.ID `mapstructure:"storage"`
}

var _ component.Config = (*Config)(nil)

// Validate rejects an empty predicate, because the full log is too large to send, and unusable limits.
func (cfg *Config) Validate() error {
	switch {
	case strings.TrimSpace(cfg.Predicate) == "":
		return errors.New("predicate must not be empty")
	case cfg.MaxLogAge < 0:
		return errors.New("max_log_age must not be negative")
	case cfg.MaxLineBytes < minLineBytes:
		return errors.New("max_line_bytes must be at least 1024")
	case cfg.RestartMinDelay <= 0:
		return errors.New("restart_min_delay must be positive")
	case cfg.RestartMaxDelay < cfg.RestartMinDelay:
		return errors.New("restart_max_delay must not be below restart_min_delay")
	}
	return nil
}
