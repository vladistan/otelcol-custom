// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package ottlparity

import (
	"context"
	"strings"
	"testing"

	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/pmetric"
)

func logsOf(res map[string]any, bodies ...string) plog.Logs {
	ld := plog.NewLogs()
	rl := ld.ResourceLogs().AppendEmpty()
	_ = rl.Resource().Attributes().FromRaw(res)
	sl := rl.ScopeLogs().AppendEmpty()
	for _, b := range bodies {
		lr := sl.LogRecords().AppendEmpty()
		lr.Body().SetStr(b)
		lr.SetSeverityText("INFO")
		lr.SetSeverityNumber(plog.SeverityNumberInfo)
	}
	return ld
}

// setAttr is a stand-in component: it sets one attribute on every record.
func setAttr(key, value string) LogsProcessor {
	return func(_ context.Context, in plog.Logs) (plog.Logs, error) {
		out := plog.NewLogs()
		in.CopyTo(out)
		for _, rl := range out.ResourceLogs().All() {
			for _, sl := range rl.ScopeLogs().All() {
				for _, lr := range sl.LogRecords().All() {
					lr.Attributes().PutStr(key, value)
				}
			}
		}
		return out, nil
	}
}

func passThrough(_ context.Context, in plog.Logs) (plog.Logs, error) {
	out := plog.NewLogs()
	in.CopyTo(out)
	return out, nil
}

func TestDiffLogs_StandInThatDiffersInOneAttribute_ReportsThatField(t *testing.T) {
	in := logsOf(map[string]any{"host.name": "alpha"}, "line one")
	old, err := OTTLTransformLogs(`set(log.attributes["tier"], "edge")`)
	if err != nil {
		t.Fatal(err)
	}

	got, err := Compare(context.Background(), old, setAttr("tier", "core"), in)
	if err != nil {
		t.Fatal(err)
	}

	if len(got) != 1 || got[0].Key != "resource[0].scope[0].record[0].attr.tier" || got[0].Old != "Str:edge" || got[0].New != "Str:core" {
		t.Fatalf("differences = %+v, want only the tier attribute", got)
	}
}

func TestDiffLogs_EqualOutputs_HaveNoDifferences(t *testing.T) {
	in := logsOf(map[string]any{"host.name": "alpha"}, "line one", "line two")
	old, err := OTTLTransformLogs(`set(log.attributes["tier"], "edge")`)
	if err != nil {
		t.Fatal(err)
	}

	got, err := Compare(context.Background(), old, setAttr("tier", "edge"), in)
	if err != nil {
		t.Fatal(err)
	}

	if len(got) != 0 {
		t.Fatalf("differences = %+v, want none", got)
	}
}

func TestCompare_InputNoRuleMatches_IsIdenticalWithAndWithoutTheComponent(t *testing.T) {
	in := logsOf(map[string]any{"host.name": "alpha"}, "nothing to match")
	withOTTL, err := OTTLTransformLogs(`set(log.attributes["tier"], "edge") where IsMatch(log.body, "^matches nothing$")`)
	if err != nil {
		t.Fatal(err)
	}

	got, err := Compare(context.Background(), passThrough, withOTTL, in)
	if err != nil {
		t.Fatal(err)
	}

	if len(got) != 0 {
		t.Fatalf("differences = %+v, want none for an unmatched input", got)
	}
}

func TestDiffLogs_ReportsBodySeverityResourceAndDroppedRecords(t *testing.T) {
	in := logsOf(map[string]any{"host.name": "alpha"}, "keep", "drop")
	changed := func(_ context.Context, l plog.Logs) (plog.Logs, error) {
		out := plog.NewLogs()
		l.CopyTo(out)
		rl := out.ResourceLogs().At(0)
		rl.Resource().Attributes().PutStr("host.name", "beta")
		lrs := rl.ScopeLogs().At(0).LogRecords()
		lrs.At(0).Body().SetStr("kept, rewritten")
		lrs.At(0).SetSeverityText("WARN")
		lrs.At(0).SetSeverityNumber(plog.SeverityNumberWarn)
		lrs.RemoveIf(func(lr plog.LogRecord) bool { return lr.Body().Str() == "drop" })
		return out, nil
	}

	got, err := Compare(context.Background(), passThrough, changed, in)
	if err != nil {
		t.Fatal(err)
	}

	want := map[string]bool{
		"resource[0].attr.host.name":                     true,
		"resource[0].scope[0].records":                   true,
		"resource[0].scope[0].record[0].body":            true,
		"resource[0].scope[0].record[0].severity":        true,
		"resource[0].scope[0].record[0].severity_number": true,
		"resource[0].scope[0].record[1].body":            true,
	}
	for _, d := range got {
		delete(want, d.Key)
	}
	if len(want) != 0 {
		t.Fatalf("differences = %+v, missing %v", got, want)
	}
}

func TestOTTLFilterLogs_DroppedRecordsShowAsDifferences(t *testing.T) {
	in := logsOf(nil, "keep", "noise")
	filter, err := OTTLFilterLogs(`IsMatch(log.body, "^noise$")`)
	if err != nil {
		t.Fatal(err)
	}

	got, err := Compare(context.Background(), passThrough, filter, in)
	if err != nil {
		t.Fatal(err)
	}

	if len(got) == 0 || got[0].Key != "resource[0].scope[0].records" || got[0].Old != "2" || got[0].New != "1" {
		t.Fatalf("differences = %+v, want a record count of 2 against 1 first", got)
	}
}

type recorder struct{ errors []string }

func (r *recorder) Helper() {}
func (r *recorder) Errorf(format string, args ...any) {
	r.errors = append(r.errors, strings.TrimSpace(format))
}

func TestCheck_UnapprovedDifferenceFails_ApprovedOneDoesNot(t *testing.T) {
	diffs := []Difference{{Key: "resource[0].scope[0].record[0].attr.tier", Old: "Str:edge", New: "Str:core"}}

	var failing recorder
	Check(&failing, diffs, nil)
	var approved recorder
	Check(&approved, diffs, []string{"resource[0].scope[0].record[0].attr.tier"})
	var byPrefix recorder
	Check(&byPrefix, diffs, []string{"resource[0].scope[0].record[0].attr.*"})

	if len(failing.errors) != 1 || len(approved.errors) != 0 || len(byPrefix.errors) != 0 {
		t.Fatalf("failing = %v approved = %v byPrefix = %v", failing.errors, approved.errors, byPrefix.errors)
	}
}

func TestCheck_ApprovedEntryThatNeverShows_Fails(t *testing.T) {
	var r recorder

	Check(&r, nil, []string{"resource[0].attr.gone"})

	if len(r.errors) != 1 {
		t.Fatalf("errors = %v, want the stale approval reported", r.errors)
	}
}

func TestDiffMetrics_ReportsAttributeValueAndDroppedPoint(t *testing.T) {
	build := func(val float64, n int, attr string) pmetric.Metrics {
		md := pmetric.NewMetrics()
		rm := md.ResourceMetrics().AppendEmpty()
		rm.Resource().Attributes().PutStr("host.name", "alpha")
		m := rm.ScopeMetrics().AppendEmpty().Metrics().AppendEmpty()
		m.SetName("process.cpu.time")
		g := m.SetEmptyGauge()
		for i := 0; i < n; i++ {
			dp := g.DataPoints().AppendEmpty()
			dp.SetDoubleValue(val)
			dp.Attributes().PutStr("state", attr)
		}
		return md
	}

	got := DiffMetrics(build(1, 2, "user"), build(2, 1, "system"))

	keys := map[string]bool{}
	for _, d := range got {
		keys[d.Key] = true
	}
	for _, k := range []string{
		"resource[0].scope[0].metric[0].points",
		"resource[0].scope[0].metric[0].point[0].value",
		"resource[0].scope[0].metric[0].point[0].attr.state",
	} {
		if !keys[k] {
			t.Errorf("missing difference %s in %+v", k, got)
		}
	}
	if len(DiffMetrics(build(1, 2, "user"), build(1, 2, "user"))) != 0 {
		t.Error("equal metrics differ")
	}
}

func gaugeMetrics(name string, values ...float64) pmetric.Metrics {
	md := pmetric.NewMetrics()
	m := md.ResourceMetrics().AppendEmpty().ScopeMetrics().AppendEmpty().Metrics().AppendEmpty()
	m.SetName(name)
	g := m.SetEmptyGauge()
	for _, v := range values {
		g.DataPoints().AppendEmpty().SetDoubleValue(v)
	}
	return md
}

func TestOTTLFilterMetrics_DropsMatchingPointsAndEmptyMetrics(t *testing.T) {
	p, err := OTTLFilterMetrics(`metric.name == "process.cpu.time" and value_double < 5.0`)
	if err != nil {
		t.Fatal(err)
	}

	out, err := p(context.Background(), gaugeMetrics("process.cpu.time", 1, 5, 9))
	if err != nil {
		t.Fatal(err)
	}
	if got := out.DataPointCount(); got != 2 {
		t.Errorf("kept %d points, want 2", got)
	}

	out, err = p(context.Background(), gaugeMetrics("process.cpu.time", 1, 2))
	if err != nil {
		t.Fatal(err)
	}
	if out.ResourceMetrics().Len() != 0 {
		t.Errorf("empty metric and resource are kept: %d resources", out.ResourceMetrics().Len())
	}
}

func TestOTTLFilterMetrics_BadCondition_ReturnsError(t *testing.T) {
	if _, err := OTTLFilterMetrics(`not a condition (`); err == nil {
		t.Error("want an error for a bad condition")
	}
}

func TestCompareMetrics_ListsDifferenceBetweenProcessors(t *testing.T) {
	drop, err := OTTLFilterMetrics(`metric.name == "process.cpu.time" and value_double < 5.0`)
	if err != nil {
		t.Fatal(err)
	}
	keep := func(_ context.Context, in pmetric.Metrics) (pmetric.Metrics, error) { return in, nil }
	in := gaugeMetrics("process.cpu.time", 1, 9)

	diffs, err := CompareMetrics(context.Background(), drop, keep, in)
	if err != nil {
		t.Fatal(err)
	}
	if len(diffs) == 0 {
		t.Error("want a difference for the dropped point")
	}
	if in.DataPointCount() != 2 {
		t.Error("input was changed")
	}
	same, err := CompareMetrics(context.Background(), keep, keep, in)
	if err != nil || len(same) != 0 {
		t.Errorf("same processor differs: %v %v", same, err)
	}
}

func TestOTTLFilterMetricsConsumer_FiltersInPlaceAndReusable(t *testing.T) {
	c, err := OTTLFilterMetricsConsumer(`metric.name == "process.cpu.time" and value_double < 5.0`)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		in := gaugeMetrics("process.cpu.time", 1, 9)
		if err := c.ConsumeMetrics(context.Background(), in); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := OTTLFilterMetricsConsumer(`bad (`); err == nil {
		t.Error("want an error for a bad condition")
	}
}

func TestOTTLFilterMetricsByMetric_DropsWholeMetric(t *testing.T) {
	p, err := OTTLFilterMetricsByMetric(`IsMatch(name, "^process\\.")`)
	if err != nil {
		t.Fatal(err)
	}
	out, err := p(context.Background(), gaugeMetrics("process.cpu.time", 1, 9))
	if err != nil {
		t.Fatal(err)
	}
	if out.DataPointCount() != 0 {
		t.Errorf("kept %d points, want 0", out.DataPointCount())
	}
}

func TestOTTLTransformMetrics_ResourceContext_SetsResourceAttribute(t *testing.T) {
	p, err := OTTLTransformMetrics("resource", `set(attributes["site"], "lab")`)
	if err != nil {
		t.Fatal(err)
	}
	out, err := p(context.Background(), gaugeMetrics("process.cpu.time", 1))
	if err != nil {
		t.Fatal(err)
	}
	got, _ := out.ResourceMetrics().At(0).Resource().Attributes().Get("site")
	if got.Str() != "lab" {
		t.Errorf("site = %q, want lab", got.Str())
	}
}

func TestOTTLTransformMetrics_BadStatement_ReturnsError(t *testing.T) {
	if _, err := OTTLTransformMetrics("resource", `not a statement (`); err == nil {
		t.Error("want an error for a bad statement")
	}
}
