// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package awsinventoryreceiver

import (
	"context"
	"sync"
	"time"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/receiver"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.uber.org/zap"
)

type invReceiver struct {
	logger   *zap.Logger
	cfg      *Config
	consumer consumer.Logs
	version  string

	clients  clientFactory
	retry    retryPolicy
	now      func() time.Time
	failures metric.Int64Counter

	// warned holds the account and region pairs whose last read failed, so a
	// repeating failure is logged once and its recovery is logged too.
	warned map[string]bool

	cancel context.CancelFunc
	wg     sync.WaitGroup
}

func newReceiver(settings receiver.Settings, cfg *Config, next consumer.Logs) *invReceiver {
	r := &invReceiver{
		logger:   settings.Logger,
		cfg:      cfg,
		consumer: next,
		version:  settings.BuildInfo.Version,
		clients:  newAWSFactory(),
		retry:    defaultRetry(),
		now:      time.Now,
		warned:   map[string]bool{},
	}
	counter, err := settings.MeterProvider.Meter(scopeName).Int64Counter("otelcol_aws_inventory_failures",
		metric.WithDescription("Reads of an account and region that failed."))
	if err != nil {
		r.logger.Debug("Cannot create the failure counter")
	} else {
		r.failures = counter
	}
	return r
}

func (r *invReceiver) Start(ctx context.Context, _ component.Host) error {
	ctx, r.cancel = context.WithCancel(context.WithoutCancel(ctx))
	r.wg.Add(1)
	go r.run(ctx)
	r.logger.Info("AWS inventory receiver started", zap.Int("accounts", len(r.cfg.Accounts)), zap.Duration("interval", r.cfg.CollectionInterval))
	return nil
}

func (r *invReceiver) Shutdown(context.Context) error {
	if r.cancel != nil {
		r.cancel()
	}
	r.wg.Wait()
	return nil
}

func (r *invReceiver) run(ctx context.Context) {
	defer r.wg.Done()
	ticker := time.NewTicker(r.cfg.CollectionInterval)
	defer ticker.Stop()
	r.pollOnce(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			r.pollOnce(ctx)
		}
	}
}

// pollOnce reads every account and region in turn. A failure is counted and
// logged and the next pair is still read.
func (r *invReceiver) pollOnce(ctx context.Context) {
	for _, acct := range r.cfg.Accounts {
		for _, region := range acct.Regions {
			if ctx.Err() != nil {
				return
			}
			r.readPair(ctx, acct, region)
		}
	}
}

func (r *invReceiver) readPair(ctx context.Context, acct AccountConfig, region string) {
	key := acct.Name + "/" + region
	fields := []zap.Field{zap.String("account", acct.Name), zap.String("region", region)}
	err := r.readAndSend(ctx, acct, region)
	if err == nil {
		if r.warned[key] {
			delete(r.warned, key)
			r.logger.Info("AWS inventory read recovered", fields...)
		}
		return
	}
	if r.failures != nil {
		r.failures.Add(ctx, 1, metric.WithAttributes(attribute.String("account", acct.Name), attribute.String("region", region)))
	}
	if !r.warned[key] {
		r.warned[key] = true
		r.logger.Warn("AWS inventory read failed", append(fields, zap.Error(err))...)
	}
}

func (r *invReceiver) readAndSend(ctx context.Context, acct AccountConfig, region string) error {
	api, err := r.clients.client(ctx, acct, region)
	if err != nil {
		return err
	}
	rows, err := collectRows(ctx, api, r.retry)
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		return nil
	}
	return r.consumer.ConsumeLogs(ctx, buildLogs(r.version, acct.Name, region, rows, r.now()))
}
