// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package awsinventoryreceiver

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/confmap"
)

func validConfig() *Config {
	return &Config{
		CollectionInterval: defaultInterval,
		Accounts: []AccountConfig{
			{Name: "acct-a", RoleARN: "arn:aws:iam::acct-a:role/inventory-ro", ExternalID: "ext", Regions: []string{"region-1", "region-2"}},
			{Name: "acct-b", Regions: []string{"region-1"}},
		},
	}
}

func TestDefaultConfig(t *testing.T) {
	cfg := createDefaultConfig().(*Config)
	assert.Equal(t, 5*time.Minute, cfg.CollectionInterval)
	assert.Empty(t, cfg.Accounts)
	assert.Error(t, cfg.Validate(), "a default config has no accounts")
}

func TestConfigValidateAcceptsAFullConfig(t *testing.T) {
	assert.NoError(t, validConfig().Validate())
}

func TestConfigValidateRejects(t *testing.T) {
	tests := []struct {
		name    string
		mutate  func(*Config)
		wantErr string
	}{
		{"no accounts", func(c *Config) { c.Accounts = nil }, "accounts must not be empty"},
		{"unnamed account", func(c *Config) { c.Accounts[0].Name = "" }, "name must be set"},
		{"duplicate account", func(c *Config) { c.Accounts[1].Name = "acct-a" }, "duplicate account"},
		{"no regions", func(c *Config) { c.Accounts[0].Regions = nil }, "regions must not be empty"},
		{"empty region", func(c *Config) { c.Accounts[0].Regions = []string{""} }, "region 0 is empty"},
		{"duplicate region", func(c *Config) { c.Accounts[0].Regions = []string{"region-1", "region-1"} }, "duplicate region"},
		{"external id without role", func(c *Config) { c.Accounts[0].RoleARN = "" }, "external_id needs role_arn"},
		{"zero interval", func(c *Config) { c.CollectionInterval = 0 }, "collection_interval must be at least"},
		{"negative interval", func(c *Config) { c.CollectionInterval = -time.Minute }, "collection_interval must be at least"},
		{"interval under a minute", func(c *Config) { c.CollectionInterval = 30 * time.Second }, "collection_interval must be at least"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := validConfig()
			tc.mutate(cfg)
			err := cfg.Validate()
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.wantErr)
		})
	}
}

func TestConfigUnmarshalKeepsTheDefaultInterval(t *testing.T) {
	cfg := createDefaultConfig().(*Config)
	conf := confmap.NewFromStringMap(map[string]any{
		"accounts": []any{map[string]any{"name": "acct-a", "role_arn": "arn:aws:iam::acct-a:role/ro", "regions": []any{"region-1"}}},
	})
	require.NoError(t, conf.Unmarshal(cfg))
	assert.Equal(t, defaultInterval, cfg.CollectionInterval)
	assert.Equal(t, "arn:aws:iam::acct-a:role/ro", cfg.Accounts[0].RoleARN)
	assert.NoError(t, cfg.Validate())
}

func TestConfigUnmarshalReadsTheInterval(t *testing.T) {
	cfg := createDefaultConfig().(*Config)
	conf := confmap.NewFromStringMap(map[string]any{
		"collection_interval": "10m",
		"accounts":            []any{map[string]any{"name": "acct-a", "regions": []any{"region-1"}}},
	})
	require.NoError(t, conf.Unmarshal(cfg))
	assert.Equal(t, 10*time.Minute, cfg.CollectionInterval)
}

func TestConfigIsAValidComponentConfig(t *testing.T) {
	assert.NoError(t, componenttest.CheckConfigStruct(createDefaultConfig()))
}
