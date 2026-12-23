// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package windowseventlogcapreceiver

import (
	"context"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/receiver"
	"go.opentelemetry.io/collector/receiver/xreceiver"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"

	"github.com/open-telemetry/opentelemetry-collector-contrib/receiver/windowseventlogreceiver"

	"github.com/vladistan/otelcol-custom/receiver/windowseventlogcapreceiver/internal/logcap"
)

// Config is the upstream receiver's config, so existing configs keep working.
type Config = windowseventlogreceiver.WindowsLogConfig

// deprecatedType is the alias upstream still accepts; its constant is in an internal package.
var deprecatedType = component.MustNewType("windowseventlog")

// NewFactory returns the upstream factory under its type (windows_event_log) and alias, with Error records
// of its logger limited to one per distinct message, error and channel in 5 minutes.
func NewFactory() receiver.Factory {
	up := windowseventlogreceiver.NewFactory()
	create := func(ctx context.Context, set receiver.Settings, cfg component.Config, next consumer.Logs) (receiver.Logs, error) {
		set.Logger = set.Logger.WithOptions(zap.WrapCore(func(c zapcore.Core) zapcore.Core {
			return logcap.Wrap(c, logcap.Options{})
		}))
		return up.CreateLogs(ctx, set, cfg, next)
	}
	return xreceiver.NewFactory(
		up.Type(),
		up.CreateDefaultConfig,
		xreceiver.WithLogs(create, up.LogsStability()),
		xreceiver.WithDeprecatedTypeAlias(deprecatedType),
	)
}
