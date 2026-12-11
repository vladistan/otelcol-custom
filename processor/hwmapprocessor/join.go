// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package hwmapprocessor

import (
	"errors"
	"fmt"

	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// Operations a join may use.
const (
	opRatio      = "ratio"
	opDifference = "difference"
)

// Join pairs the points of two metrics that share an index value within one resource and one batch,
// and combines the pair into one gauge point.
type Join struct {
	// Name identifies the join in errors; it must be unique among joins.
	Name string `mapstructure:"name"`
	// First is the dividend or minuend; its attributes and timestamps go to the output.
	First JoinInput `mapstructure:"first"`
	// Second is the divisor or subtrahend.
	Second JoinInput `mapstructure:"second"`
	// Operation is "ratio" (first over second) or "difference" (first minus second).
	Operation string `mapstructure:"operation"`
	// Target is the name of the output metric.
	Target string `mapstructure:"target"`
	// Unit of the output; empty gives 1 for a ratio and the unit of First for a difference.
	Unit string `mapstructure:"unit"`
	// Unknown lists values that mean "unknown" in either input; such a pair gives no point.
	Unknown []float64 `mapstructure:"unknown_values"`
}

// JoinInput names one input metric and the attribute that holds its index.
type JoinInput struct {
	Metric string `mapstructure:"metric"`
	Index  string `mapstructure:"index"`
}

func (c *Config) validateJoins() []error {
	var errs []error
	seen := make(map[string]bool, len(c.Joins))
	for i := range c.Joins {
		j := &c.Joins[i]
		if err := j.validate(); err != nil {
			label := j.Name
			if label == "" {
				label = fmt.Sprintf("#%d", i+1)
			}
			errs = append(errs, fmt.Errorf("join %q: %w", label, err))
			continue
		}
		if seen[j.Name] {
			errs = append(errs, fmt.Errorf("join %q: the name is used twice", j.Name))
		}
		seen[j.Name] = true
	}
	return errs
}

func (j *Join) validate() error {
	switch {
	case j.Name == "":
		return errors.New("name is missing")
	case j.First.Metric == "" || j.Second.Metric == "":
		return errors.New("first.metric and second.metric are required")
	case j.First.Metric == j.Second.Metric:
		return errors.New("first and second name the same metric")
	case j.First.Index == "" || j.Second.Index == "":
		return errors.New("first.index and second.index are required")
	case j.Operation != opRatio && j.Operation != opDifference:
		return fmt.Errorf("operation %q is not ratio or difference", j.Operation)
	case j.Target == "":
		return errors.New("target is missing")
	case j.Unit != "" && !units[j.Unit]:
		return fmt.Errorf("unknown unit %q", j.Unit)
	}
	return nil
}

// joinPlan is a Join prepared for use.
type joinPlan struct {
	Join
	unknown map[float64]bool
}

func compileJoin(j *Join) *joinPlan {
	p := &joinPlan{Join: *j, unknown: make(map[float64]bool, len(j.Unknown))}
	for _, v := range j.Unknown {
		p.unknown[v] = true
	}
	return p
}

// joinPoint is one input point with its index and the scope it came from.
type joinPoint struct {
	dp    pmetric.NumberDataPoint
	val   float64
	isInt bool
	scope int
	unit  string
}

// join replaces the input points of j in rm with the combined points. Every input point is
// consumed: a pair gives one point or none, an unpaired point is counted.
func (r *run) join(j *joinPlan, rm pmetric.ResourceMetrics) {
	sms := rm.ScopeMetrics()
	first, firstOrder := r.collect(j.First, sms)
	second, _ := r.collect(j.Second, sms)

	outs := make([][]joinOut, sms.Len())
	for _, idx := range firstOrder {
		for _, a := range first[idx] {
			b, paired := second[idx]
			if !paired || len(b) == 0 {
				r.countUnjoined(j.First.Metric)
				continue
			}
			if val, isInt, ok := r.combine(j, a, b[0]); ok {
				outs[a.scope] = append(outs[a.scope], joinOut{src: a, val: val, isInt: isInt})
			}
			second[idx] = b[1:]
		}
	}
	for _, rest := range second {
		for range rest {
			r.countUnjoined(j.Second.Metric)
		}
	}
	for i := 0; i < sms.Len(); i++ {
		sm := sms.At(i)
		sm.Metrics().RemoveIf(func(m pmetric.Metric) bool {
			if m.Name() != j.First.Metric && m.Name() != j.Second.Metric {
				return false
			}
			return pointCount(m) > 0 && (m.Type() == pmetric.MetricTypeGauge || m.Type() == pmetric.MetricTypeSum)
		})
		if len(outs[i]) == 0 {
			continue
		}
		m := sm.Metrics().AppendEmpty()
		m.SetName(j.Target)
		m.SetUnit(j.outUnit(outs[i][0].src.unit))
		dps := m.SetEmptyGauge().DataPoints()
		for _, o := range outs[i] {
			nd := dps.AppendEmpty()
			copyHeader(nd, o.src.dp)
			if o.isInt {
				nd.SetIntValue(int64(o.val))
			} else {
				nd.SetDoubleValue(o.val)
			}
		}
	}
}

type joinOut struct {
	src   joinPoint
	val   float64
	isInt bool
}

func (j *joinPlan) outUnit(firstUnit string) string {
	switch {
	case j.Unit != "":
		return j.Unit
	case j.Operation == opRatio:
		return "1"
	}
	return firstUnit
}

// combine applies the operation; ok is false for an unknown value or a zero divisor.
func (r *run) combine(j *joinPlan, a, b joinPoint) (val float64, isInt, ok bool) {
	if j.unknown[a.val] || j.unknown[b.val] {
		return 0, false, false
	}
	if j.Operation == opRatio {
		if b.val == 0 {
			r.countUnjoined(j.Second.Metric)
			return 0, false, false
		}
		return a.val / b.val, false, true
	}
	return a.val - b.val, a.isInt && b.isInt, true
}

// collect gathers the number points of the input metric by index value, in order of first
// appearance. A point without the index or without a number is counted and left out.
func (r *run) collect(in JoinInput, sms pmetric.ScopeMetricsSlice) (map[string][]joinPoint, []string) {
	byIndex := map[string][]joinPoint{}
	var order []string
	for i := 0; i < sms.Len(); i++ {
		ms := sms.At(i).Metrics()
		for k := 0; k < ms.Len(); k++ {
			m := ms.At(k)
			if m.Name() != in.Metric {
				continue
			}
			var dps pmetric.NumberDataPointSlice
			switch m.Type() {
			case pmetric.MetricTypeGauge:
				dps = m.Gauge().DataPoints()
			case pmetric.MetricTypeSum:
				dps = m.Sum().DataPoints()
			default:
				continue
			}
			for n := 0; n < dps.Len(); n++ {
				dp := dps.At(n)
				idx, hasIdx := dp.Attributes().Get(in.Index)
				val, isInt, hasNum := numberOf(dp)
				if !hasIdx || !hasNum {
					r.countUnjoined(in.Metric)
					continue
				}
				key := idx.AsString()
				if _, seen := byIndex[key]; !seen {
					order = append(order, key)
				}
				byIndex[key] = append(byIndex[key], joinPoint{dp: dp, val: val, isInt: isInt, scope: i, unit: m.Unit()})
			}
		}
	}
	return byIndex, order
}

func (r *run) countUnjoined(name string) {
	r.e.unjoined.Add(r.ctx, 1, metric.WithAttributes(attribute.String("metric", clean(name))))
}
