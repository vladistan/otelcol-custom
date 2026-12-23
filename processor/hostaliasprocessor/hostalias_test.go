// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package hostaliasprocessor

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/pdata/ptrace"
	"go.opentelemetry.io/collector/processor"
	"go.opentelemetry.io/collector/processor/processortest"
)

func cfgFor(file string) *Config {
	return &Config{Table: filepath.Join("testdata", file)}
}

func settings() processor.Settings {
	return processortest.NewNopSettings(component.MustNewType(typeStr))
}

func metricsFor(hosts ...string) pmetric.Metrics {
	md := pmetric.NewMetrics()
	for _, h := range hosts {
		rm := md.ResourceMetrics().AppendEmpty()
		if h != "" {
			rm.Resource().Attributes().PutStr("host.name", h)
		}
		rm.Resource().Attributes().PutStr("host.id", "id-"+h)
		m := rm.ScopeMetrics().AppendEmpty().Metrics().AppendEmpty()
		m.SetName("system.uptime")
		m.SetEmptyGauge().DataPoints().AppendEmpty().SetDoubleValue(1)
	}
	return md
}

func runMetrics(t *testing.T, cfg *Config, in pmetric.Metrics) pmetric.Metrics {
	t.Helper()
	sink := new(consumertest.MetricsSink)
	p, err := NewFactory().CreateMetrics(context.Background(), settings(), cfg, sink)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.ConsumeMetrics(context.Background(), in); err != nil {
		t.Fatal(err)
	}
	all := sink.AllMetrics()
	if len(all) != 1 {
		t.Fatalf("got %d batches, want 1", len(all))
	}
	return all[0]
}

func displayOf(md pmetric.Metrics, i int) (string, bool) {
	v, ok := md.ResourceMetrics().At(i).Resource().Attributes().Get("host.display_name")
	if !ok {
		return "", false
	}
	return v.Str(), true
}

func TestMetrics_ListedHost_GetsDisplayName(t *testing.T) {
	out := runMetrics(t, cfgFor("hosts.yaml"), metricsFor("node-a.example.net", "node-b.example.net"))

	if got, ok := displayOf(out, 0); !ok || got != "Alpha Node" {
		t.Errorf("resource 0 display = %q, %v", got, ok)
	}
	if got, ok := displayOf(out, 1); !ok || got != "Bravo" {
		t.Errorf("resource 1 display = %q, %v", got, ok)
	}
}

func TestMetrics_DisplayNameWithSpaces_Kept(t *testing.T) {
	out := runMetrics(t, cfgFor("hosts.yaml"), metricsFor("node-c"))

	if got, _ := displayOf(out, 0); got != "Charlie Storage Box" {
		t.Errorf("display = %q", got)
	}
}

func TestMetrics_CaseDiffers_NoMatch(t *testing.T) {
	out := runMetrics(t, cfgFor("hosts.yaml"), metricsFor("NODE-A.example.net", "Node-C"))

	for i := 0; i < 2; i++ {
		if got, ok := displayOf(out, i); ok {
			t.Errorf("resource %d got display %q, want none", i, got)
		}
	}
}

func TestMetrics_UnlistedAndNoHostName_Untouched(t *testing.T) {
	out := runMetrics(t, cfgFor("hosts.yaml"), metricsFor("other", ""))

	for i := 0; i < 2; i++ {
		if _, ok := displayOf(out, i); ok {
			t.Errorf("resource %d got a display name", i)
		}
	}
	if out.ResourceMetrics().At(0).Resource().Attributes().Len() != 2 {
		t.Error("unlisted resource attributes changed")
	}
}

func TestMetrics_ExistingDisplayName_Overwritten(t *testing.T) {
	in := metricsFor("node-b.example.net", "other")
	for i := 0; i < 2; i++ {
		in.ResourceMetrics().At(i).Resource().Attributes().PutStr("host.display_name", "old")
	}

	out := runMetrics(t, cfgFor("hosts.yaml"), in)

	if got, _ := displayOf(out, 0); got != "Bravo" {
		t.Errorf("listed display = %q, want Bravo", got)
	}
	if got, _ := displayOf(out, 1); got != "old" {
		t.Errorf("unlisted display = %q, want old", got)
	}
}

func TestMetrics_EmptyTable_ChangesNothing(t *testing.T) {
	cfg := cfgFor("empty.yaml")
	if err := cfg.Validate(); err != nil {
		t.Fatalf("empty table must validate: %v", err)
	}
	in := metricsFor("node-a.example.net", "")
	want := pmetric.NewMetrics()
	in.CopyTo(want)

	out := runMetrics(t, cfg, in)

	if out.ResourceMetrics().Len() != 2 {
		t.Fatal("resource count changed")
	}
	for i := 0; i < 2; i++ {
		got := out.ResourceMetrics().At(i).Resource().Attributes().AsRaw()
		if !reflect.DeepEqual(got, want.ResourceMetrics().At(i).Resource().Attributes().AsRaw()) {
			t.Error("attributes changed")
		}
		if _, ok := displayOf(out, i); ok {
			t.Errorf("resource %d got a display name", i)
		}
	}
}

func TestLogsAndTraces_PassUnchanged(t *testing.T) {
	cfg := cfgFor("hosts.yaml")
	ls := new(consumertest.LogsSink)
	lp, err := NewFactory().CreateLogs(context.Background(), settings(), cfg, ls)
	if err != nil {
		t.Fatal(err)
	}
	ld := plog.NewLogs()
	rl := ld.ResourceLogs().AppendEmpty()
	rl.Resource().Attributes().PutStr("host.name", "node-a.example.net")
	rl.ScopeLogs().AppendEmpty().LogRecords().AppendEmpty().Body().SetStr("hi")
	if err := lp.ConsumeLogs(context.Background(), ld); err != nil {
		t.Fatal(err)
	}
	if _, ok := ls.AllLogs()[0].ResourceLogs().At(0).Resource().Attributes().Get("host.display_name"); ok {
		t.Error("logs got a display name")
	}

	ts := new(consumertest.TracesSink)
	tp, err := NewFactory().CreateTraces(context.Background(), settings(), cfg, ts)
	if err != nil {
		t.Fatal(err)
	}
	td := ptrace.NewTraces()
	rs := td.ResourceSpans().AppendEmpty()
	rs.Resource().Attributes().PutStr("host.name", "node-a.example.net")
	rs.ScopeSpans().AppendEmpty().Spans().AppendEmpty().SetName("s")
	if err := tp.ConsumeTraces(context.Background(), td); err != nil {
		t.Fatal(err)
	}
	if _, ok := ts.AllTraces()[0].ResourceSpans().At(0).Resource().Attributes().Get("host.display_name"); ok {
		t.Error("traces got a display name")
	}
}

func TestValidate_TableProblems(t *testing.T) {
	cases := []struct {
		name string
		cfg  *Config
		want []string
	}{
		{"unset", &Config{}, []string{"table"}},
		{"missing file", &Config{Table: "testdata/nope.yaml"}, []string{"testdata/nope.yaml"}},
		{"duplicate", cfgFor("duplicate.yaml"), []string{"row 2", "node-a"}},
		{"empty key", cfgFor("empty_key.yaml"), []string{"row 2"}},
	}
	for _, c := range cases {
		err := c.cfg.Validate()
		if err == nil {
			t.Errorf("%s: want an error", c.name)
			continue
		}
		for _, w := range c.want {
			if !strings.Contains(err.Error(), w) {
				t.Errorf("%s: error %q lacks %q", c.name, err, w)
			}
		}
	}
}

func TestFactory_BadTable_FailsCreate(t *testing.T) {
	_, err := NewFactory().CreateMetrics(context.Background(), settings(), cfgFor("duplicate.yaml"), new(consumertest.MetricsSink))
	if err == nil || !strings.Contains(err.Error(), "row 2") {
		t.Fatalf("err = %v", err)
	}
}

func TestFactory_TypeAndDefault(t *testing.T) {
	f := NewFactory()
	if f.Type() != component.MustNewType("hostalias") {
		t.Errorf("type = %v", f.Type())
	}
	if f.CreateDefaultConfig().(*Config).Table != "" {
		t.Error("default table must be empty")
	}
}

func TestValidate_UnknownRowKey_NamesTheFileTheRowAndTheKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "table.yaml")
	if err := os.WriteFile(path, []byte("- host: a\n  display_name: A\n- host: b\n  display_nme: B\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	err := (&Config{Table: path}).Validate()

	if err == nil {
		t.Fatal("Validate accepted a row with an unknown key")
	}
	for _, want := range []string{path, "row 2", `"display_nme"`} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want it to hold %q", err, want)
		}
	}
}

func TestValidate_EmptyList_IsAnEmptyTable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "table.yaml")
	if err := os.WriteFile(path, []byte("[]\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := (&Config{Table: path}).Validate(); err != nil {
		t.Fatal(err)
	}
}

func classOf(md pmetric.Metrics, i int) (string, bool) {
	v, ok := md.ResourceMetrics().At(i).Resource().Attributes().Get("host.class")
	if !ok {
		return "", false
	}
	return v.Str(), true
}

func withClass(md pmetric.Metrics, i int, class string) {
	md.ResourceMetrics().At(i).Resource().Attributes().PutStr("host.class", class)
}

func TestMetrics_RowWithHostClass_GetsBothAttributes(t *testing.T) {
	out := runMetrics(t, cfgFor("classes.yaml"), metricsFor("node-a.example.net"))

	if got, ok := displayOf(out, 0); !ok || got != "Alpha Node" {
		t.Errorf("display = %q, %v", got, ok)
	}
	if got, ok := classOf(out, 0); !ok || got != "storage" {
		t.Errorf("class = %q, %v", got, ok)
	}
}

func TestMetrics_RowWithoutHostClass_LeavesExistingClass(t *testing.T) {
	in := metricsFor("node-b.example.net")
	withClass(in, 0, "edge")
	out := runMetrics(t, cfgFor("classes.yaml"), in)

	if got, _ := displayOf(out, 0); got != "Bravo" {
		t.Errorf("display = %q", got)
	}
	if got, ok := classOf(out, 0); !ok || got != "edge" {
		t.Errorf("class = %q, %v", got, ok)
	}
}

func TestMetrics_TableWithoutHostClassKey_LoadsAndLeavesClass(t *testing.T) {
	cfg := cfgFor("hosts.yaml")
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	in := metricsFor("node-a.example.net")
	withClass(in, 0, "edge")
	out := runMetrics(t, cfg, in)

	if got, ok := classOf(out, 0); !ok || got != "edge" {
		t.Errorf("class = %q, %v", got, ok)
	}
}

func TestMetrics_MatchedRow_ReplacesExistingHostClass(t *testing.T) {
	in := metricsFor("node-a.example.net")
	withClass(in, 0, "edge")
	out := runMetrics(t, cfgFor("classes.yaml"), in)

	if got, _ := classOf(out, 0); got != "storage" {
		t.Errorf("class = %q, want storage", got)
	}
}

func TestMetrics_UnlistedHost_ResourceUnchanged(t *testing.T) {
	in := metricsFor("node-z.example.net")
	withClass(in, 0, "edge")
	want := in.ResourceMetrics().At(0).Resource().Attributes().AsRaw()
	out := runMetrics(t, cfgFor("classes.yaml"), in)

	if got := out.ResourceMetrics().At(0).Resource().Attributes().AsRaw(); !reflect.DeepEqual(got, want) {
		t.Errorf("attributes = %v, want %v", got, want)
	}
}

func TestMetrics_ClassOnlyRow_LeavesDisplayNameUnset(t *testing.T) {
	out := runMetrics(t, cfgFor("classes.yaml"), metricsFor("node-c.example.net"))

	if got, ok := displayOf(out, 0); ok {
		t.Errorf("display = %q, want unset", got)
	}
	if got, ok := classOf(out, 0); !ok || got != "edge" {
		t.Errorf("class = %q, %v", got, ok)
	}
}

func TestMetrics_ClassOnlyRow_KeepsExistingDisplayName(t *testing.T) {
	in := metricsFor("node-c.example.net")
	in.ResourceMetrics().At(0).Resource().Attributes().PutStr("host.display_name", "Preset")
	out := runMetrics(t, cfgFor("classes.yaml"), in)

	if got, ok := displayOf(out, 0); !ok || got != "Preset" {
		t.Errorf("display = %q, %v", got, ok)
	}
	if got, ok := classOf(out, 0); !ok || got != "edge" {
		t.Errorf("class = %q, %v", got, ok)
	}
}

func TestMetrics_DisplayNameOnlyRow_SetsNameAndNoClass(t *testing.T) {
	out := runMetrics(t, cfgFor("classes.yaml"), metricsFor("node-d.example.net"))

	if got, ok := displayOf(out, 0); !ok || got != "Delta" {
		t.Errorf("display = %q, %v", got, ok)
	}
	if got, ok := classOf(out, 0); ok {
		t.Errorf("class = %q, want unset", got)
	}
}
