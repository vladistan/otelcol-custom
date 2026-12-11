// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package thresholdprocessor

import (
	"context"
	"strings"

	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/processor/processorhelper"
)

const pressurePrefix = "system.pressure."

type thresholdProcessor struct {
	thresholds map[string]float64
	dropCgroup bool
}

func newProcessor(cfg *Config) *thresholdProcessor {
	t := make(map[string]float64, len(cfg.Thresholds))
	for k, v := range cfg.Thresholds {
		t[k] = v
	}
	return &thresholdProcessor{thresholds: t, dropCgroup: cfg.DropCgroupPressure}
}

// process drops the points and removes the metrics, scopes and resources the drop left empty. A
// metric that arrived empty is left alone.
func (p *thresholdProcessor) process(_ context.Context, md pmetric.Metrics) (pmetric.Metrics, error) {
	md.ResourceMetrics().RemoveIf(func(rm pmetric.ResourceMetrics) bool {
		rm.ScopeMetrics().RemoveIf(func(sm pmetric.ScopeMetrics) bool {
			sm.Metrics().RemoveIf(p.dropMetric)
			return sm.Metrics().Len() == 0
		})
		return rm.ScopeMetrics().Len() == 0
	})
	if md.ResourceMetrics().Len() == 0 {
		return md, processorhelper.ErrSkipProcessingData
	}
	return md, nil
}

// dropMetric reports whether the metric is removed: a system.pressure.* metric when cgroup
// dropping is on, or a gauge or sum whose points all fall below the threshold.
func (p *thresholdProcessor) dropMetric(m pmetric.Metric) bool {
	th, hasRow := p.thresholds[m.Name()]
	cg := p.dropCgroup && strings.HasPrefix(m.Name(), pressurePrefix)
	if cg {
		return true
	}
	if !hasRow {
		return false
	}
	var dps pmetric.NumberDataPointSlice
	switch m.Type() {
	case pmetric.MetricTypeGauge:
		dps = m.Gauge().DataPoints()
	case pmetric.MetricTypeSum:
		dps = m.Sum().DataPoints()
	default:
		return false
	}
	before := dps.Len()
	dps.RemoveIf(func(dp pmetric.NumberDataPoint) bool {
		return below(dp, th)
	})
	return before > 0 && dps.Len() == 0
}

func below(dp pmetric.NumberDataPoint, th float64) bool {
	if dp.ValueType() == pmetric.NumberDataPointValueTypeInt {
		return float64(dp.IntValue()) < th
	}
	return dp.DoubleValue() < th
}
