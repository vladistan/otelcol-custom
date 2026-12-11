// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package identityprocessor

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/processor/processortest"
)

const table = `
- receiver_id: switch-a
  service_name: net-switch
  host_name: switch-a.example
- receiver_id: printer-b
  host_name: printer-b.example
`

func writeTable(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "identity.yaml")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func run(t *testing.T, cfg *Config, md pmetric.Metrics) pmetric.Metrics {
	t.Helper()
	sink := new(consumertest.MetricsSink)
	set := processortest.NewNopSettings(component.MustNewType(typeStr))
	proc, err := NewFactory().CreateMetrics(context.Background(), set, cfg, sink)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := proc.Start(context.Background(), componenttest.NewNopHost()); err != nil {
		t.Fatalf("start: %v", err)
	}
	if err := proc.ConsumeMetrics(context.Background(), md); err != nil {
		t.Fatalf("consume: %v", err)
	}
	if len(sink.AllMetrics()) != 1 {
		t.Fatalf("got %d batches, want 1", len(sink.AllMetrics()))
	}
	return sink.AllMetrics()[0]
}

func snmpData() pmetric.Metrics {
	md := pmetric.NewMetrics()
	rm := md.ResourceMetrics().AppendEmpty()
	rm.Resource().Attributes().PutStr("host.name", "192.0.2.1")
	rm.Resource().Attributes().PutStr("service.name", "snmp")
	rm.ScopeMetrics().AppendEmpty().Metrics().AppendEmpty().SetName("snmp.uptime")
	return md
}

func TestListedIDGetsBothAttributesOverwritten(t *testing.T) {
	out := run(t, &Config{TableFile: writeTable(t, table), ReceiverID: "switch-a"}, snmpData())

	attrs := out.ResourceMetrics().At(0).Resource().Attributes().AsRaw()
	if attrs["service.name"] != "net-switch" || attrs["host.name"] != "switch-a.example" {
		t.Errorf("attributes = %v", attrs)
	}
}

func TestRowWithoutServiceNameKeepsTheServiceName(t *testing.T) {
	out := run(t, &Config{TableFile: writeTable(t, table), ReceiverID: "printer-b"}, snmpData())

	attrs := out.ResourceMetrics().At(0).Resource().Attributes().AsRaw()
	if attrs["service.name"] != "snmp" || attrs["host.name"] != "printer-b.example" {
		t.Errorf("attributes = %v", attrs)
	}
}

func TestUnlistedIDLeavesDataUnchanged(t *testing.T) {
	want := snmpData()

	out := run(t, &Config{TableFile: writeTable(t, table), ReceiverID: "unknown"}, snmpData())

	if out.ResourceMetrics().At(0).Resource().Attributes().AsRaw()["host.name"] != "192.0.2.1" ||
		out.ResourceMetrics().At(0).Resource().Attributes().AsRaw()["service.name"] != "snmp" ||
		out.MetricCount() != want.MetricCount() {
		t.Errorf("data changed for an id with no row: %v", out.ResourceMetrics().At(0).Resource().Attributes().AsRaw())
	}
}

func TestEmptyTableLeavesDataUnchanged(t *testing.T) {
	out := run(t, &Config{TableFile: writeTable(t, ""), ReceiverID: "switch-a"}, snmpData())

	if got := out.ResourceMetrics().At(0).Resource().Attributes().AsRaw()["host.name"]; got != "192.0.2.1" {
		t.Errorf("host.name = %v", got)
	}
}

func TestStartFailsOnMissingFileAndDuplicateKey(t *testing.T) {
	for name, path := range map[string]string{
		"missing":   filepath.Join(t.TempDir(), "none.yaml"),
		"duplicate": writeTable(t, "- receiver_id: a\n- receiver_id: a\n"),
	} {
		p := &identityProcessor{cfg: &Config{TableFile: path, ReceiverID: "a"}}
		if err := p.Start(context.Background(), componenttest.NewNopHost()); err == nil {
			t.Errorf("%s: Start returned no error", name)
		}
	}
}

func TestValidateNamesEachMissingOption(t *testing.T) {
	err := (&Config{}).Validate()
	if err == nil || !strings.Contains(err.Error(), "table_file") || !strings.Contains(err.Error(), "receiver_id") {
		t.Errorf("Validate = %v", err)
	}
	if err := (&Config{TableFile: "x", ReceiverID: "y"}).Validate(); err != nil {
		t.Errorf("valid config rejected: %v", err)
	}
}

func TestFactoryType(t *testing.T) {
	if got, want := NewFactory().Type(), component.MustNewType("identity"); got != want {
		t.Fatalf("type = %v, want %v", got, want)
	}
}

func TestCreateRejectsInvalidConfig(t *testing.T) {
	set := processortest.NewNopSettings(component.MustNewType(typeStr))
	proc, err := NewFactory().CreateMetrics(context.Background(), set, &Config{}, new(consumertest.MetricsSink))
	if err == nil || proc != nil {
		t.Errorf("CreateMetrics = %v, %v; want an error", proc, err)
	}
}

func TestStartFailsOnAnUnknownRowKeyAndNamesTheFileRowAndKey(t *testing.T) {
	path := writeTable(t, "- receiver_id: a\n- receiver_id: b\n  extra_key: typo\n")
	p := &identityProcessor{cfg: &Config{TableFile: path, ReceiverID: "a"}}

	err := p.Start(context.Background(), componenttest.NewNopHost())

	if err == nil {
		t.Fatal("Start accepted a row with an unknown key")
	}
	for _, want := range []string{path, "row 2", `"extra_key"`} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want it to hold %q", err, want)
		}
	}
}

func TestStartAcceptsAnEmptyListAsAnEmptyTable(t *testing.T) {
	p := &identityProcessor{cfg: &Config{TableFile: writeTable(t, "[]\n"), ReceiverID: "a"}}

	if err := p.Start(context.Background(), componenttest.NewNopHost()); err != nil {
		t.Fatal(err)
	}
}
