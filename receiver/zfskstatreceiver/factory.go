// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package zfskstatreceiver

import (
	"context"
	"time"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/receiver"
)

const (
	typeStr   = "zfskstat"
	stability = component.StabilityLevelDevelopment
)

// NewFactory returns the factory the builder registers once the manifest lists this module.
func NewFactory() receiver.Factory {
	return receiver.NewFactory(
		component.MustNewType(typeStr),
		createDefaultConfig,
		receiver.WithMetrics(createMetricsReceiver, stability),
	)
}

func createDefaultConfig() component.Config {
	return &Config{
		CollectionInterval: 60 * time.Second,
		KstatPath:          "/proc/spl/kstat/zfs",
		ArcStats:           true,
		MaxDatasets:        100,
		Txg:                true,
		Source:             sourceAuto,
		IoctlDevice:        "/dev/zfs",
	}
}

func createMetricsReceiver(
	_ context.Context,
	settings receiver.Settings,
	cfg component.Config,
	next consumer.Metrics,
) (receiver.Metrics, error) {
	return newReceiver(settings, cfg.(*Config), next), nil
}
