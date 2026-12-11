// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package macbootreceiver

import (
	"context"
	"sync"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/receiver"
)

const (
	typeStr   = "macboot"
	stability = component.StabilityLevelDevelopment
)

// newSource builds the boot data source; tests replace it with a fake.
var newSource = func() bootSource { return systemSource{} }

// instances holds one receiver per configuration, so the metrics and the logs pipeline share it.
var instances = struct {
	mu sync.Mutex
	m  map[*Config]*bootReceiver
}{m: map[*Config]*bootReceiver{}}

// NewFactory returns the factory the builder registers once the manifest lists this module.
func NewFactory() receiver.Factory {
	return receiver.NewFactory(
		component.MustNewType(typeStr),
		createDefaultConfig,
		receiver.WithMetrics(createMetrics, stability),
		receiver.WithLogs(createLogs, stability),
	)
}

func createDefaultConfig() component.Config { return &Config{} }

func sharedReceiver(settings receiver.Settings, cfg component.Config) *bootReceiver {
	rcfg := cfg.(*Config)
	instances.mu.Lock()
	defer instances.mu.Unlock()
	if r, ok := instances.m[rcfg]; ok {
		return r
	}
	r := newReceiver(settings, rcfg, newSource())
	instances.m[rcfg] = r
	return r
}

func createMetrics(_ context.Context, settings receiver.Settings, cfg component.Config, next consumer.Metrics) (receiver.Metrics, error) {
	r := sharedReceiver(settings, cfg)
	r.setMetrics(next)
	return r, nil
}

func createLogs(_ context.Context, settings receiver.Settings, cfg component.Config, next consumer.Logs) (receiver.Logs, error) {
	r := sharedReceiver(settings, cfg)
	r.setLogs(next)
	return r, nil
}

func forget(cfg *Config) {
	instances.mu.Lock()
	defer instances.mu.Unlock()
	delete(instances.m, cfg)
}
