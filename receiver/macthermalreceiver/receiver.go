// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package macthermalreceiver

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"time"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/receiver"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.uber.org/zap"
)

const (
	scopeName            = "github.com/vladistan/otelcol-custom/receiver/macthermalreceiver"
	metricFanSpeed       = "system.fan.speed"
	metricCPUTemperature = "system.cpu.temperature"
	metricPackagePower   = "system.cpu.package.power"
	metricCPUPower       = "system.cpu.power"
	metricThermalLevel   = "system.thermal.level"
	counterKeysMissing   = "otelcol_macthermal_keys_missing"
)

// sysctlReader is injected so tests answer without asking the kernel.
type sysctlReader func(name string) (uint32, error)

type thermalReceiver struct {
	logger      *zap.Logger
	config      *Config
	consumer    consumer.Metrics
	open        smcOpener
	readSysctl  sysctlReader
	keysMissing metric.Int64Counter

	cancel context.CancelFunc
	wg     sync.WaitGroup

	// The fields below belong to the collect goroutine.
	source      smcSource
	smcFailed   bool
	levelFailed bool
}

func newReceiver(settings receiver.Settings, cfg *Config, next consumer.Metrics, open smcOpener, readSysctl sysctlReader) (*thermalReceiver, error) {
	counter, err := settings.TelemetrySettings.MeterProvider.Meter(scopeName).Int64Counter(
		counterKeysMissing,
		metric.WithDescription("SMC keys the model did not answer with a usable value."),
		metric.WithUnit("{key}"),
	)
	if err != nil {
		return nil, fmt.Errorf("cannot create the %s counter: %w", counterKeysMissing, err)
	}
	return &thermalReceiver{
		logger: settings.Logger, config: cfg, consumer: next,
		open: open, readSysctl: readSysctl, keysMissing: counter,
	}, nil
}

// Start runs the loop on its own context: the one the host passes may end once Start returns.
func (r *thermalReceiver) Start(_ context.Context, _ component.Host) error {
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel = cancel
	r.wg.Add(1)
	go r.collect(ctx)
	r.logger.Info("macOS thermal receiver started",
		zap.Duration("collection_interval", r.config.CollectionInterval))
	return nil
}

// Shutdown stops the loop and closes the SMC connection.
func (r *thermalReceiver) Shutdown(context.Context) error {
	if r.cancel != nil {
		r.cancel()
	}
	r.wg.Wait()
	return r.closeSource()
}

func (r *thermalReceiver) collect(ctx context.Context) {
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

func (r *thermalReceiver) scrapeAndSend(ctx context.Context) {
	md := r.scrape(time.Now())
	if ctx.Err() != nil || md.DataPointCount() == 0 {
		return
	}
	if err := r.consumer.ConsumeMetrics(context.WithoutCancel(ctx), md); err != nil {
		r.logger.Error("Failed to send thermal metrics", zap.Error(err))
	}
}

// scrape reads the SMC keys and the thermal level once. A key the model does
// not answer gives no point and one count; a failed source gives no SMC point.
func (r *thermalReceiver) scrape(at time.Time) pmetric.Metrics {
	md := pmetric.NewMetrics()
	sm := md.ResourceMetrics().AppendEmpty().ScopeMetrics().AppendEmpty()
	sm.Scope().SetName(scopeName)
	out := &gaugeSet{scope: sm, at: pcommon.NewTimestampFromTime(at), byName: map[string]pmetric.Metric{}}

	r.scrapeSMC(out)
	r.scrapeThermalLevel(out)
	return md
}

func (r *thermalReceiver) scrapeSMC(out *gaugeSet) {
	source, err := r.openSource()
	if err != nil {
		r.warnOnce(&r.smcFailed, "Cannot open the SMC", err)
		return
	}
	if err := r.readFans(source, out); err != nil {
		r.dropSource(err)
		return
	}
	if err := r.readTemperaturesAndPower(source, out); err != nil {
		r.dropSource(err)
		return
	}
	r.smcFailed = false
}

func (r *thermalReceiver) readFans(source smcSource, out *gaugeSet) error {
	count, ok, err := r.firstAnswer(source, []string{keyFanCount}, func(n float64) bool { return n >= 0 && n <= maxFans })
	if err != nil || !ok {
		return err
	}
	for index := range int(count) {
		for _, kind := range fanKinds {
			key := fmt.Sprintf("F%d%s", index, fanKeySuffixes[kind])
			speed, ok, err := r.firstAnswer(source, []string{key}, func(n float64) bool { return n >= 0 && n < maxFanRPM })
			if err != nil {
				return err
			}
			if ok {
				point := out.add(metricFanSpeed, "{rpm}", "Fan speed in revolutions per minute.")
				point.SetDoubleValue(speed)
				point.Attributes().PutStr("fan.index", strconv.Itoa(index))
				point.Attributes().PutStr("fan.kind", kind)
			}
		}
	}
	return nil
}

func (r *thermalReceiver) readTemperaturesAndPower(source smcSource, out *gaugeSet) error {
	validTemperature := func(n float64) bool { return n > 0 && n < maxTemperatureCelsius }
	for _, sensor := range []struct {
		name string
		keys []string
	}{{"die", dieKeys}, {"package", packageKeys}, {"proximity", proximityKeys}} {
		celsius, ok, err := r.firstAnswer(source, sensor.keys, validTemperature)
		if err != nil {
			return err
		}
		if ok {
			point := out.add(metricCPUTemperature, "Cel", "CPU temperature in degrees Celsius.")
			point.SetDoubleValue(celsius)
			point.Attributes().PutStr("sensor", sensor.name)
		}
	}
	validPower := func(n float64) bool { return n >= 0 && n < maxPowerWatts }
	for _, rail := range []struct {
		metric, description string
		keys                []string
	}{
		{metricPackagePower, "CPU package power in watts.", powerKeys},
		{metricCPUPower, "CPU input rail (high side) power in watts.", highSideKeys},
	} {
		watts, ok, err := r.firstAnswer(source, rail.keys, validPower)
		if err != nil {
			return err
		}
		if ok {
			out.add(rail.metric, "W", rail.description).SetDoubleValue(watts)
		}
	}
	return nil
}

// firstAnswer returns the first candidate key whose value decodes and passes valid.
// With no answer it counts keys[0] as missing. A failed read is returned as an error.
func (r *thermalReceiver) firstAnswer(source smcSource, keys []string, valid func(float64) bool) (float64, bool, error) {
	for _, key := range keys {
		raw, err := source.Read(key)
		if errors.Is(err, errKeyMissing) {
			continue
		}
		if err != nil {
			return 0, false, err
		}
		number, err := decodeSMC(raw)
		if err != nil {
			r.logger.Debug("Cannot decode an SMC key", zap.String("key", key), zap.Error(err))
			continue
		}
		if valid(number) {
			return number, true, nil
		}
	}
	r.keysMissing.Add(context.Background(), 1, metric.WithAttributes(attribute.String("key", keys[0])))
	return 0, false, nil
}

func (r *thermalReceiver) scrapeThermalLevel(out *gaugeSet) {
	level, err := r.readSysctl(r.config.ThermalLevelSysctl)
	if err != nil {
		r.warnOnce(&r.levelFailed, "Cannot read the thermal level", err, zap.String("sysctl", r.config.ThermalLevelSysctl))
		return
	}
	r.levelFailed = false
	out.add(metricThermalLevel, "1", "Thermal level the kernel reports; 0 means no throttling.").SetIntValue(int64(level))
}

func (r *thermalReceiver) openSource() (smcSource, error) {
	if r.source != nil {
		return r.source, nil
	}
	source, err := r.open()
	if err != nil {
		return nil, err
	}
	r.source = source
	return source, nil
}

// dropSource closes a source after a failed read, so the next scrape opens a new one.
func (r *thermalReceiver) dropSource(cause error) {
	r.warnOnce(&r.smcFailed, "Cannot read the SMC", cause)
	if err := r.closeSource(); err != nil {
		r.logger.Debug("Cannot close the SMC", zap.Error(err))
	}
}

func (r *thermalReceiver) closeSource() error {
	source := r.source
	r.source = nil
	if source == nil {
		return nil
	}
	return source.Close()
}

// warnOnce logs a failure once and stays quiet until the next success.
func (r *thermalReceiver) warnOnce(failed *bool, message string, cause error, fields ...zap.Field) {
	if !*failed {
		r.logger.Warn(message, append(fields, zap.Error(cause))...)
	}
	*failed = true
}

// gaugeSet builds one gauge metric per name and adds a point to it.
type gaugeSet struct {
	scope  pmetric.ScopeMetrics
	at     pcommon.Timestamp
	byName map[string]pmetric.Metric
}

func (g *gaugeSet) add(name, unit, description string) pmetric.NumberDataPoint {
	m, ok := g.byName[name]
	if !ok {
		m = g.scope.Metrics().AppendEmpty()
		m.SetName(name)
		m.SetUnit(unit)
		m.SetDescription(description)
		m.SetEmptyGauge()
		g.byName[name] = m
	}
	point := m.Gauge().DataPoints().AppendEmpty()
	point.SetTimestamp(g.at)
	return point
}
