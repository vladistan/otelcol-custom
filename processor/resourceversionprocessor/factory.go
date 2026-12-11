// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package resourceversionprocessor

import (
	"context"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/processor"
)

const (
	typeStr = "resourceversion"
)

// collectorVersion is set by the main package at startup
var collectorVersion = "unknown"

// collectorCommit is the commit the binary was built from; empty or "unknown" means it is not known.
var collectorCommit = ""

// SetCollectorVersion sets the collector version (called from main.go)
func SetCollectorVersion(version string) {
	collectorVersion = version
}

// SetCollectorCommit sets the build commit (called from main.go). The processor writes no commit
// attribute for an empty or "unknown" commit.
func SetCollectorCommit(commit string) {
	collectorCommit = commit
}

// NewFactory creates a factory for the resourceversion processor.
func NewFactory() processor.Factory {
	return processor.NewFactory(
		component.MustNewType(typeStr),
		createDefaultConfig,
		processor.WithLogs(createLogsProcessor, component.StabilityLevelDevelopment),
		processor.WithMetrics(createMetricsProcessor, component.StabilityLevelDevelopment),
		processor.WithTraces(createTracesProcessor, component.StabilityLevelDevelopment),
	)
}

func createDefaultConfig() component.Config {
	return &Config{
		Role: "edge",
	}
}

func createLogsProcessor(
	ctx context.Context,
	set processor.Settings,
	cfg component.Config,
	nextConsumer consumer.Logs,
) (processor.Logs, error) {
	c := cfg.(*Config)
	return newLogsProcessor(c, nextConsumer), nil
}

func createMetricsProcessor(
	ctx context.Context,
	set processor.Settings,
	cfg component.Config,
	nextConsumer consumer.Metrics,
) (processor.Metrics, error) {
	c := cfg.(*Config)
	return newMetricsProcessor(c, nextConsumer), nil
}

func createTracesProcessor(
	ctx context.Context,
	set processor.Settings,
	cfg component.Config,
	nextConsumer consumer.Traces,
) (processor.Traces, error) {
	c := cfg.(*Config)
	return newTracesProcessor(c, nextConsumer), nil
}
