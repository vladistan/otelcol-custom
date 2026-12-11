// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package ipsecreceiver

import (
	"context"
	"sync"
	"time"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/receiver"
	"go.uber.org/zap"
)

type ipsecReceiver struct {
	logger   *zap.Logger
	config   *Config
	consumer consumer.Metrics
	run      runFunc
	started  time.Time

	cancel context.CancelFunc
	wg     sync.WaitGroup

	// The fields below belong to the collect goroutine.
	baselined   bool
	seen        map[string]string // IKE SA key to connection
	events      map[string]*eventCounts
	lastProblem string
	viciWarned  bool
	counters    *counterTracker
}

func newReceiver(settings receiver.Settings, cfg *Config, next consumer.Metrics) *ipsecReceiver {
	return &ipsecReceiver{
		logger: settings.Logger, config: cfg, consumer: next, run: runStatusall,
		seen: map[string]string{}, events: map[string]*eventCounts{}, counters: newCounterTracker(),
	}
}

// Start runs the loop on its own context: the one the host passes may end once Start returns.
func (r *ipsecReceiver) Start(_ context.Context, _ component.Host) error {
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel = cancel
	r.started = time.Now()
	r.wg.Add(1)
	go r.collect(ctx)
	r.logger.Info("IPsec receiver started",
		zap.Duration("collection_interval", r.config.CollectionInterval),
		zap.String("vici_socket", r.config.ViciSocket),
		zap.Bool("fallback", r.config.Fallback))
	return nil
}

func (r *ipsecReceiver) Shutdown(context.Context) error {
	if r.cancel != nil {
		r.cancel()
	}
	r.wg.Wait()
	return nil
}

func (r *ipsecReceiver) collect(ctx context.Context) {
	defer r.wg.Done()
	ticker := time.NewTicker(r.config.CollectionInterval)
	defer ticker.Stop()
	r.scrapeAndSend(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			r.scrapeAndSend(ctx)
		}
	}
}

func (r *ipsecReceiver) scrapeAndSend(ctx context.Context) {
	md := r.scrape(ctx, time.Now())
	if ctx.Err() != nil || md.DataPointCount() == 0 {
		return
	}
	if err := r.consumer.ConsumeMetrics(context.WithoutCancel(ctx), md); err != nil {
		r.logger.Error("Failed to send IPsec metrics", zap.Error(err))
	}
}

// scrape reads once. A failure gives no metrics and is logged once per change
// of reason, with the reason only, never the source text. An unusable vici
// socket is logged once per outage.
func (r *ipsecReceiver) scrape(ctx context.Context, at time.Time) pmetric.Metrics {
	g := gather(ctx, r.config, r.run)
	switch {
	case g.viciDown == "":
		r.viciWarned = false
	case !r.viciWarned && r.config.Fallback:
		r.viciWarned = true
		r.logger.Warn("IPsec vici socket unusable, using the statusall fallback", zap.String("reason", g.viciDown))
	}
	if g.err != nil {
		if g.err.Error() != r.lastProblem {
			r.lastProblem = g.err.Error()
			r.logger.Warn("IPsec source unavailable", zap.String("source", g.source), zap.String("reason", g.err.Error()))
		}
		return pmetric.NewMetrics()
	}
	r.lastProblem = ""
	r.track(g.sas)
	return buildMetrics(g.sas, r.events, r.counters, at, r.started)
}

// track counts IKE SAs that appeared or vanished since the last good read. The
// first good read only sets the baseline.
func (r *ipsecReceiver) track(sas []ikeSA) {
	now := map[string]string{}
	for _, ike := range sas {
		now[ike.conn+"/"+ike.id] = ike.conn
		if r.events[ike.conn] == nil {
			r.events[ike.conn] = &eventCounts{}
		}
	}
	if r.baselined {
		for k, conn := range now {
			if _, ok := r.seen[k]; !ok {
				r.events[conn].established++
			}
		}
		for k, conn := range r.seen {
			if _, ok := now[k]; !ok {
				if r.events[conn] == nil {
					r.events[conn] = &eventCounts{}
				}
				r.events[conn].deleted++
			}
		}
	}
	r.seen, r.baselined = now, true
}
