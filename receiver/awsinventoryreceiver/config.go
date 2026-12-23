// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package awsinventoryreceiver

import (
	"errors"
	"fmt"
	"time"

	"go.opentelemetry.io/collector/component"
)

const (
	defaultInterval = 5 * time.Minute
	minInterval     = time.Minute
)

// Config lists the accounts and regions to read and how often.
type Config struct {
	CollectionInterval time.Duration   `mapstructure:"collection_interval"`
	Accounts           []AccountConfig `mapstructure:"accounts"`
}

// AccountConfig is one AWS account: the read-only role to assume, if any, and the regions to read.
type AccountConfig struct {
	Name       string   `mapstructure:"name"`
	RoleARN    string   `mapstructure:"role_arn"`
	ExternalID string   `mapstructure:"external_id"`
	Regions    []string `mapstructure:"regions"`
}

var _ component.Config = (*Config)(nil)

// Validate checks the interval, the accounts and their regions.
func (c *Config) Validate() error {
	if c.CollectionInterval < minInterval {
		return fmt.Errorf("collection_interval must be at least %s", minInterval)
	}
	if len(c.Accounts) == 0 {
		return errors.New("accounts must not be empty")
	}
	names := map[string]bool{}
	for i, a := range c.Accounts {
		if err := a.validate(i, names); err != nil {
			return err
		}
	}
	return nil
}

func (a AccountConfig) validate(index int, seen map[string]bool) error {
	if a.Name == "" {
		return fmt.Errorf("account %d: name must be set", index)
	}
	if seen[a.Name] {
		return fmt.Errorf("duplicate account name %q", a.Name)
	}
	seen[a.Name] = true
	if len(a.Regions) == 0 {
		return fmt.Errorf("account %q: regions must not be empty", a.Name)
	}
	regions := map[string]bool{}
	for i, r := range a.Regions {
		if r == "" {
			return fmt.Errorf("account %q: region %d is empty", a.Name, i)
		}
		if regions[r] {
			return fmt.Errorf("account %q: duplicate region %q", a.Name, r)
		}
		regions[r] = true
	}
	if a.ExternalID != "" && a.RoleARN == "" {
		return fmt.Errorf("account %q: external_id needs role_arn", a.Name)
	}
	return nil
}
