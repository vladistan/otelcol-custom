// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// cspell:ignore macos

package macoslogstreamreceiver

import (
	"context"
	"errors"
	"runtime"
	"time"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/receiver"
)

const (
	typeStr   = "macos_log_stream"
	stability = component.StabilityLevelDevelopment

	// childGrace is how long a child may take to end after SIGTERM before it is killed.
	childGrace = 5 * time.Second

	defaultPredicate = "messageType == 'fault' OR messageType == 'error' OR subsystem == 'com.apple.CrashReporter' OR process == 'ReportCrash'"
)

// NewFactory returns the factory the builder registers once the manifest lists this module.
func NewFactory() receiver.Factory {
	return receiver.NewFactory(
		component.MustNewType(typeStr),
		createDefaultConfig,
		receiver.WithLogs(createLogsReceiver, stability),
	)
}

func createDefaultConfig() component.Config {
	return &Config{
		Predicate:       defaultPredicate,
		MaxLogAge:       time.Hour,
		MaxLineBytes:    1 << 20,
		SaveInterval:    defaultSaveInterval,
		MaxSavedKeys:    defaultMaxSaved,
		RestartMinDelay: time.Second,
		RestartMaxDelay: time.Minute,
	}
}

func createLogsReceiver(
	_ context.Context,
	settings receiver.Settings,
	cfg component.Config,
	next consumer.Logs,
) (receiver.Logs, error) {
	if runtime.GOOS != "darwin" {
		return nil, errors.New("the macos_log_stream receiver runs on macOS only")
	}
	return newReceiver(settings, cfg.(*Config), next, execStarter(logPath, childGrace), systemClock{})
}
