// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package sourcetagprocessor

import (
	"errors"
	"fmt"
	"strings"

	"go.opentelemetry.io/collector/component"
)

const (
	providerAWS   = "aws"
	providerGCP   = "gcp"
	providerAzure = "azure"
)

// Config selects the rule set. Provider has no default, so a missing setting fails at startup unless
// file_paths holds rows; then an empty provider runs the file path rules alone.
type Config struct {
	Provider  string     `mapstructure:"provider"`
	FilePaths []FilePath `mapstructure:"file_paths"`
	// FileFallback is true when absent. False limits the file tags to the records whose path a row matches.
	FileFallback *bool `mapstructure:"file_fallback"`
}

func (cfg *Config) fileFallback() bool { return cfg.FileFallback == nil || *cfg.FileFallback }

// FilePath is one row of the path table: a record whose log.file.path contains the substring gets the
// service.name and the log.source of the row. A row sets either or both. Rows are tried in order and the
// last matching row that sets a value wins for that value.
type FilePath struct {
	Contains    string `mapstructure:"contains"`
	ServiceName string `mapstructure:"service_name"`
	LogSource   string `mapstructure:"log_source"`
}

func (cfg *Config) Validate() error {
	for i, row := range cfg.FilePaths {
		if err := row.validate(); err != nil {
			return fmt.Errorf("file_paths[%d]: %w", i, err)
		}
	}
	switch cfg.Provider {
	case providerAWS, providerGCP, providerAzure:
		return nil
	case "":
		if len(cfg.FilePaths) > 0 {
			return nil
		}
	}
	return fmt.Errorf("provider must be one of %s, %s, %s; got %q", providerAWS, providerGCP, providerAzure, cfg.Provider)
}

func (row FilePath) validate() error {
	if row.Contains == "" {
		return errors.New("contains must not be empty")
	}
	if row.ServiceName == "" && row.LogSource == "" {
		return fmt.Errorf("service_name or log_source must be set for contains %q", row.Contains)
	}
	return nil
}

func contains(s, sub string) bool { return strings.Contains(s, sub) }

var _ component.Config = (*Config)(nil)
