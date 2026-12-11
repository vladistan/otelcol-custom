// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package hostaliasprocessor

import (
	"context"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/processor"
)

const (
	typeStr   = "hostalias"
	stability = component.StabilityLevelDevelopment
)

// NewFactory returns the factory the builder registers once the manifest lists this module.
func NewFactory() processor.Factory {
	return processor.NewFactory(
		component.MustNewType(typeStr),
		func() component.Config { return &Config{} },
		processor.WithMetrics(createMetrics, stability),
		processor.WithLogs(createLogs, stability),
		processor.WithTraces(createTraces, stability),
	)
}

func createMetrics(_ context.Context, _ processor.Settings, cfg component.Config, next consumer.Metrics) (processor.Metrics, error) {
	tbl, err := loadTable(cfg.(*Config).Table)
	if err != nil {
		return nil, err
	}
	return &metricsProcessor{table: tbl, next: next}, nil
}

// Logs and traces pass through so the processor can sit in any pipeline.
func createLogs(_ context.Context, _ processor.Settings, cfg component.Config, next consumer.Logs) (processor.Logs, error) {
	if _, err := loadTable(cfg.(*Config).Table); err != nil {
		return nil, err
	}
	return &passLogs{next: next}, nil
}

func createTraces(_ context.Context, _ processor.Settings, cfg component.Config, next consumer.Traces) (processor.Traces, error) {
	if _, err := loadTable(cfg.(*Config).Table); err != nil {
		return nil, err
	}
	return &passTraces{next: next}, nil
}
