// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// Package ottlparity runs captured input through the OTTL a component replaces and through the
// component, and lists every field that differs: body, severity text and number, attributes, resource
// attributes, and the records or data points kept or dropped. An item ships when the list is empty
// or every entry is approved.
package ottlparity

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/confmap"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/processor"
	"go.opentelemetry.io/collector/processor/processortest"

	"github.com/open-telemetry/opentelemetry-collector-contrib/processor/filterprocessor"
	"github.com/open-telemetry/opentelemetry-collector-contrib/processor/transformprocessor"
)

const absent = "<absent>"

// Difference is one field whose value differs between the old and the new output.
type Difference struct {
	Key string // for example resource[0].scope[0].record[1].attr.service.name
	Old string // Type:value, or <absent>
	New string
}

// LogsProcessor turns the input logs into output logs. The input may be changed.
type LogsProcessor func(ctx context.Context, in plog.Logs) (plog.Logs, error)

// ComponentLogs wraps a processor factory and config as a LogsProcessor. Each call builds a fresh
// processor, so no state carries between inputs.
func ComponentLogs(f processor.Factory, cfg component.Config) LogsProcessor {
	return func(ctx context.Context, in plog.Logs) (plog.Logs, error) {
		sink := new(consumertest.LogsSink)
		p, err := f.CreateLogs(ctx, processortest.NewNopSettings(f.Type()), cfg, sink)
		if err != nil {
			return plog.Logs{}, err
		}
		if err := p.Start(ctx, componenttest.NewNopHost()); err != nil {
			return plog.Logs{}, err
		}
		defer func() { _ = p.Shutdown(ctx) }()
		if err := p.ConsumeLogs(ctx, in); err != nil {
			return plog.Logs{}, err
		}
		out := plog.NewLogs()
		for _, l := range sink.AllLogs() {
			l.ResourceLogs().MoveAndAppendTo(out.ResourceLogs())
		}
		return out, nil
	}
}

// MetricsProcessor turns the input metrics into output metrics. The input may be changed.
type MetricsProcessor func(ctx context.Context, in pmetric.Metrics) (pmetric.Metrics, error)

// ComponentMetrics wraps a processor factory and config as a MetricsProcessor. Each call builds a
// fresh processor, so no state carries between inputs.
func ComponentMetrics(f processor.Factory, cfg component.Config) MetricsProcessor {
	return func(ctx context.Context, in pmetric.Metrics) (pmetric.Metrics, error) {
		sink := new(consumertest.MetricsSink)
		p, err := f.CreateMetrics(ctx, processortest.NewNopSettings(f.Type()), cfg, sink)
		if err != nil {
			return pmetric.Metrics{}, err
		}
		if err := p.Start(ctx, componenttest.NewNopHost()); err != nil {
			return pmetric.Metrics{}, err
		}
		defer func() { _ = p.Shutdown(ctx) }()
		if err := p.ConsumeMetrics(ctx, in); err != nil {
			return pmetric.Metrics{}, err
		}
		out := pmetric.NewMetrics()
		for _, m := range sink.AllMetrics() {
			m.ResourceMetrics().MoveAndAppendTo(out.ResourceMetrics())
		}
		return out, nil
	}
}

func buildConfig(f processor.Factory, raw map[string]any) (component.Config, error) {
	cfg := f.CreateDefaultConfig()
	if err := confmap.NewFromStringMap(raw).Unmarshal(cfg); err != nil {
		return nil, err
	}
	if v, ok := cfg.(interface{ Validate() error }); ok {
		if err := v.Validate(); err != nil {
			return nil, err
		}
	}
	return cfg, nil
}

// OTTLTransformLogs runs OTTL statements on log records through the contrib transform processor and
// stops on the first statement error.
func OTTLTransformLogs(statements ...string) (LogsProcessor, error) {
	f := transformprocessor.NewFactory()
	list := make([]any, len(statements))
	for i, s := range statements {
		list[i] = s
	}
	cfg, err := buildConfig(f, map[string]any{
		"error_mode":     "propagate",
		"log_statements": []any{map[string]any{"context": "log", "statements": list}},
	})
	if err != nil {
		return nil, err
	}
	return ComponentLogs(f, cfg), nil
}

// OTTLFilterLogs drops the log records that match any of the OTTL conditions, as the contrib filter
// processor does.
func OTTLFilterLogs(conditions ...string) (LogsProcessor, error) {
	f := filterprocessor.NewFactory()
	list := make([]any, len(conditions))
	for i, c := range conditions {
		list[i] = c
	}
	cfg, err := buildConfig(f, map[string]any{
		"error_mode": "propagate",
		"logs":       map[string]any{"log_record": list},
	})
	if err != nil {
		return nil, err
	}
	return ComponentLogs(f, cfg), nil
}

// OTTLFilterMetrics drops the data points that match any of the OTTL conditions, as the contrib
// filter processor does with its datapoint conditions. A metric or resource left empty is removed.
func OTTLFilterMetrics(conditions ...string) (MetricsProcessor, error) {
	f, cfg, err := metricsFilter("datapoint", conditions)
	if err != nil {
		return nil, err
	}
	return ComponentMetrics(f, cfg), nil
}

// OTTLFilterMetricsByMetric drops the whole metrics that match any of the OTTL conditions, as the
// contrib filter processor does with its metric conditions.
func OTTLFilterMetricsByMetric(conditions ...string) (MetricsProcessor, error) {
	f, cfg, err := metricsFilter("metric", conditions)
	if err != nil {
		return nil, err
	}
	return ComponentMetrics(f, cfg), nil
}

// OTTLFilterMetricsConsumer is the filter of OTTLFilterMetrics as one started processor that forwards
// to a discarding consumer. A benchmark builds it once and feeds it many batches.
func OTTLFilterMetricsConsumer(conditions ...string) (consumer.Metrics, error) {
	f, cfg, err := metricsFilter("datapoint", conditions)
	if err != nil {
		return nil, err
	}
	ctx := context.Background()
	p, err := f.CreateMetrics(ctx, processortest.NewNopSettings(f.Type()), cfg, consumertest.NewNop())
	if err != nil {
		return nil, err
	}
	if err := p.Start(ctx, componenttest.NewNopHost()); err != nil {
		return nil, err
	}
	return p, nil
}

func metricsFilter(context string, conditions []string) (processor.Factory, component.Config, error) {
	f := filterprocessor.NewFactory()
	list := make([]any, len(conditions))
	for i, c := range conditions {
		list[i] = c
	}
	cfg, err := buildConfig(f, map[string]any{
		"error_mode": "propagate",
		"metrics":    map[string]any{context: list},
	})
	return f, cfg, err
}

// CompareMetrics runs a copy of the input through each processor and returns the differences of the
// outputs.
func CompareMetrics(ctx context.Context, oldP, newP MetricsProcessor, in pmetric.Metrics) ([]Difference, error) {
	run := func(p MetricsProcessor) (pmetric.Metrics, error) {
		cp := pmetric.NewMetrics()
		in.CopyTo(cp)
		return p(ctx, cp)
	}
	oldOut, err := run(oldP)
	if err != nil {
		return nil, fmt.Errorf("old: %w", err)
	}
	newOut, err := run(newP)
	if err != nil {
		return nil, fmt.Errorf("new: %w", err)
	}
	return DiffMetrics(oldOut, newOut), nil
}

// Compare runs a copy of the input through each processor and returns the differences of the outputs.
func Compare(ctx context.Context, oldP, newP LogsProcessor, in plog.Logs) ([]Difference, error) {
	run := func(p LogsProcessor) (plog.Logs, error) {
		cp := plog.NewLogs()
		in.CopyTo(cp)
		return p(ctx, cp)
	}
	oldOut, err := run(oldP)
	if err != nil {
		return nil, fmt.Errorf("old: %w", err)
	}
	newOut, err := run(newP)
	if err != nil {
		return nil, fmt.Errorf("new: %w", err)
	}
	return DiffLogs(oldOut, newOut), nil
}

func val(v pcommon.Value) string { return v.Type().String() + ":" + v.AsString() }

func putMap(out map[string]string, prefix string, m pcommon.Map) {
	m.Range(func(k string, v pcommon.Value) bool {
		out[prefix+".attr."+k] = val(v)
		return true
	})
}

func flattenLogs(ld plog.Logs) map[string]string {
	out := map[string]string{}
	for i, rl := range ld.ResourceLogs().All() {
		r := fmt.Sprintf("resource[%d]", i)
		putMap(out, r, rl.Resource().Attributes())
		for j, sl := range rl.ScopeLogs().All() {
			s := fmt.Sprintf("%s.scope[%d]", r, j)
			out[s+".records"] = fmt.Sprint(sl.LogRecords().Len())
			for k, lr := range sl.LogRecords().All() {
				p := fmt.Sprintf("%s.record[%d]", s, k)
				out[p+".body"] = val(lr.Body())
				out[p+".severity"] = lr.SeverityText()
				out[p+".severity_number"] = fmt.Sprint(int32(lr.SeverityNumber()))
				putMap(out, p, lr.Attributes())
			}
		}
	}
	return out
}

func numberText(dp pmetric.NumberDataPoint) string {
	if dp.ValueType() == pmetric.NumberDataPointValueTypeInt {
		return "Int:" + fmt.Sprint(dp.IntValue())
	}
	return "Double:" + fmt.Sprint(dp.DoubleValue())
}

func flattenMetrics(md pmetric.Metrics) map[string]string {
	out := map[string]string{}
	for i, rm := range md.ResourceMetrics().All() {
		r := fmt.Sprintf("resource[%d]", i)
		putMap(out, r, rm.Resource().Attributes())
		for j, sm := range rm.ScopeMetrics().All() {
			for k, m := range sm.Metrics().All() {
				p := fmt.Sprintf("%s.scope[%d].metric[%d]", r, j, k)
				out[p+".name"] = m.Name()
				out[p+".unit"] = m.Unit()
				out[p+".type"] = m.Type().String()
				flattenPoints(out, p, m)
			}
		}
	}
	return out
}

func flattenPoints(out map[string]string, p string, m pmetric.Metric) {
	number := func(dps pmetric.NumberDataPointSlice) {
		out[p+".points"] = fmt.Sprint(dps.Len())
		for i, dp := range dps.All() {
			q := fmt.Sprintf("%s.point[%d]", p, i)
			out[q+".value"] = numberText(dp)
			putMap(out, q, dp.Attributes())
		}
	}
	switch m.Type() {
	case pmetric.MetricTypeGauge:
		number(m.Gauge().DataPoints())
	case pmetric.MetricTypeSum:
		number(m.Sum().DataPoints())
	case pmetric.MetricTypeHistogram:
		dps := m.Histogram().DataPoints()
		out[p+".points"] = fmt.Sprint(dps.Len())
		for i, dp := range dps.All() {
			q := fmt.Sprintf("%s.point[%d]", p, i)
			out[q+".value"] = fmt.Sprintf("count %d sum %v", dp.Count(), dp.Sum())
			putMap(out, q, dp.Attributes())
		}
	case pmetric.MetricTypeExponentialHistogram:
		dps := m.ExponentialHistogram().DataPoints()
		out[p+".points"] = fmt.Sprint(dps.Len())
		for i, dp := range dps.All() {
			q := fmt.Sprintf("%s.point[%d]", p, i)
			out[q+".value"] = fmt.Sprintf("count %d sum %v", dp.Count(), dp.Sum())
			putMap(out, q, dp.Attributes())
		}
	case pmetric.MetricTypeSummary:
		dps := m.Summary().DataPoints()
		out[p+".points"] = fmt.Sprint(dps.Len())
		for i, dp := range dps.All() {
			q := fmt.Sprintf("%s.point[%d]", p, i)
			out[q+".value"] = fmt.Sprintf("count %d sum %v", dp.Count(), dp.Sum())
			putMap(out, q, dp.Attributes())
		}
	}
}

// isCount marks the keys that say how many records or points were kept; they sort first.
func isCount(key string) bool {
	return strings.HasSuffix(key, ".records") || strings.HasSuffix(key, ".points")
}

func diffMaps(a, b map[string]string) []Difference {
	var out []Difference
	for k, av := range a {
		if bv, ok := b[k]; !ok {
			out = append(out, Difference{Key: k, Old: av, New: absent})
		} else if av != bv {
			out = append(out, Difference{Key: k, Old: av, New: bv})
		}
	}
	for k, bv := range b {
		if _, ok := a[k]; !ok {
			out = append(out, Difference{Key: k, Old: absent, New: bv})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if ci, cj := isCount(out[i].Key), isCount(out[j].Key); ci != cj {
			return ci
		}
		return out[i].Key < out[j].Key
	})
	return out
}

// DiffLogs lists the fields that differ between two outputs, count differences first, then by key.
func DiffLogs(oldOut, newOut plog.Logs) []Difference {
	return diffMaps(flattenLogs(oldOut), flattenLogs(newOut))
}

// DiffMetrics lists the fields that differ between two metric outputs.
func DiffMetrics(oldOut, newOut pmetric.Metrics) []Difference {
	return diffMaps(flattenMetrics(oldOut), flattenMetrics(newOut))
}

// Reporter is the part of testing.TB that Check needs.
type Reporter interface {
	Helper()
	Errorf(format string, args ...any)
}

func approvedBy(entry, key string) bool {
	if p, ok := strings.CutSuffix(entry, "*"); ok {
		return strings.HasPrefix(key, p)
	}
	return entry == key
}

// Check fails for each difference that no approved entry names, and for each approved entry that no
// difference uses. An entry is a key, or a key prefix that ends in *.
func Check(r Reporter, diffs []Difference, approved []string) {
	r.Helper()
	used := make([]bool, len(approved))
	for _, d := range diffs {
		ok := false
		for i, a := range approved {
			if approvedBy(a, d.Key) {
				used[i], ok = true, true
			}
		}
		if !ok {
			r.Errorf("unapproved difference at %s: old %s, new %s", d.Key, d.Old, d.New)
		}
	}
	for i, a := range approved {
		if !used[i] {
			r.Errorf("approved difference %s does not occur: remove it from the list", a)
		}
	}
}

// OTTLTransformMetrics runs OTTL statements in the given context (for example resource) on metrics
// through the contrib transform processor and stops on the first statement error.
func OTTLTransformMetrics(ottlContext string, statements ...string) (MetricsProcessor, error) {
	f := transformprocessor.NewFactory()
	list := make([]any, len(statements))
	for i, s := range statements {
		list[i] = s
	}
	cfg, err := buildConfig(f, map[string]any{
		"error_mode":        "propagate",
		"metric_statements": []any{map[string]any{"context": ottlContext, "statements": list}},
	})
	if err != nil {
		return nil, err
	}
	return ComponentMetrics(f, cfg), nil
}
