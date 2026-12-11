// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package kthreadprocessor

import (
	"errors"
	"fmt"
	"strings"
)

const defaultAggregateName = "kernel_threads"

var defaultPatterns = []string{"kworker*", "ksoftirqd*", "migration*"}

// Config selects which processes count as kernel threads.
type Config struct {
	// Patterns are globs on process.executable.name; * matches any run of
	// characters, including "/", and ? matches one character.
	Patterns []string `mapstructure:"patterns"`
	// AggregateName is the process.executable.name of the aggregate resource.
	AggregateName string `mapstructure:"aggregate_name"`
	// KernelParent also merges a Linux resource with no command line and no
	// executable path whose parent pid is 2, or whose pid is 2 and whose parent pid
	// is 0 or absent: the threads the kernel starts.
	KernelParent bool `mapstructure:"kernel_parent"`
}

// catchAllPatterns lists the patterns made only of * and ?, which match every
// process name (or every name of a fixed length).
func (cfg *Config) catchAllPatterns() []string {
	var out []string
	for _, pattern := range cfg.Patterns {
		if pattern != "" && strings.Trim(pattern, "*?") == "" {
			out = append(out, pattern)
		}
	}
	return out
}

// Validate rejects an empty pattern list (unless kernel_parent finds the threads), an
// empty pattern and an empty name.
func (cfg *Config) Validate() error {
	if len(cfg.Patterns) == 0 && !cfg.KernelParent {
		return errors.New("patterns must not be empty when kernel_parent is false")
	}
	for i, pattern := range cfg.Patterns {
		if pattern == "" {
			return fmt.Errorf("pattern %d is empty", i)
		}
	}
	if cfg.AggregateName == "" {
		return errors.New("aggregate_name must be set")
	}
	return nil
}
