// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// Package identityparity compares the lab scrape identity OTTL blocks with the code that replaces
// them: the service_name and host_name options of the ipmi, ipp and pve receivers and the identity
// processor in front of each snmp pipeline.
//
// All inputs are INVENTED: names are made up and addresses come from the documentation range.
//
// The receivers are driven through their public factories. Without hardware they cannot scrape, so
// the ipmi and ipp receivers poll an unreachable documentation address and send their failure
// metrics, which still go through the identity step. The pve receiver reads an in-process HTTP
// server on the loopback interface. Each receiver runs twice, once with the options and once
// without them; the lab OTTL is applied to the output of the run without options and the resource
// attributes of the two results are compared (timestamps differ between two runs, so the data
// points are not compared).
//
// The harness in test/ottlparity runs OTTL on metrics in the resource context, so the metric side
// uses it. For logs it supports only the log context, so the pve log expectation is built by
// labResourceLogs, a small function that does what the lab statement does: set the resource
// attribute and overwrite any old value.
package identityparity

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/receiver"
	"go.opentelemetry.io/collector/receiver/receivertest"

	"github.com/vladistan/otelcol-custom/processor/identityprocessor"
	"github.com/vladistan/otelcol-custom/receiver/ipmireceiver"
	"github.com/vladistan/otelcol-custom/receiver/ippreceiver"
	"github.com/vladistan/otelcol-custom/receiver/pvereceiver"
	"github.com/vladistan/otelcol-custom/test/ottlparity"
)

const wait = 20 * time.Second

// labBlock returns the statements of one lab identity block: service.name always, host.name when set.
func labBlock(service, host string) []string {
	out := []string{fmt.Sprintf(`set(attributes["service.name"], %q)`, service)}
	if host != "" {
		out = append(out, fmt.Sprintf(`set(attributes["host.name"], %q)`, host))
	}
	return out
}

// labResourceMetrics applies a lab block to the resources of a copy of md, through the harness.
func labResourceMetrics(t *testing.T, md pmetric.Metrics, service, host string) pmetric.Metrics {
	t.Helper()
	p, err := ottlparity.OTTLTransformMetrics("resource", labBlock(service, host)...)
	if err != nil {
		t.Fatalf("build OTTL: %v", err)
	}
	cp := pmetric.NewMetrics()
	md.CopyTo(cp)
	out, err := p(context.Background(), cp)
	if err != nil {
		t.Fatalf("run OTTL: %v", err)
	}
	return out
}

// labResourceLogs does what the lab log statement does in the resource context.
func labResourceLogs(ld plog.Logs, service, host string) plog.Logs {
	cp := plog.NewLogs()
	ld.CopyTo(cp)
	for i := 0; i < cp.ResourceLogs().Len(); i++ {
		attrs := cp.ResourceLogs().At(i).Resource().Attributes()
		attrs.PutStr("service.name", service)
		if host != "" {
			attrs.PutStr("host.name", host)
		}
	}
	return cp
}

func metricResources(md pmetric.Metrics) []map[string]any {
	var out []map[string]any
	for i := 0; i < md.ResourceMetrics().Len(); i++ {
		out = append(out, md.ResourceMetrics().At(i).Resource().Attributes().AsRaw())
	}
	return out
}

func logResources(ld plog.Logs) []map[string]any {
	var out []map[string]any
	for i := 0; i < ld.ResourceLogs().Len(); i++ {
		out = append(out, ld.ResourceLogs().At(i).Resource().Attributes().AsRaw())
	}
	return out
}

func requireSame(t *testing.T, what string, ottl, code []map[string]any) {
	t.Helper()
	if len(ottl) == 0 {
		t.Fatalf("%s: no resources", what)
	}
	if !reflect.DeepEqual(ottl, code) {
		t.Errorf("%s: OTTL gives %v, the options give %v", what, ottl, code)
	}
}

func startAndCollect(t *testing.T, f receiver.Factory, cfg component.Config) pmetric.Metrics {
	t.Helper()
	sink := new(consumertest.MetricsSink)
	r, err := f.CreateMetrics(context.Background(), receivertest.NewNopSettings(f.Type()), cfg, sink)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := r.Start(context.Background(), componenttest.NewNopHost()); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer func() { _ = r.Shutdown(context.Background()) }()
	deadline := time.Now().Add(wait)
	for len(sink.AllMetrics()) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("no metrics from the receiver")
		}
		time.Sleep(20 * time.Millisecond)
	}
	return sink.AllMetrics()[0]
}

func ipmiMetrics(t *testing.T, bmc string, id ipmireceiver.Identity) pmetric.Metrics {
	t.Helper()
	f := ipmireceiver.NewFactory()
	cfg := f.CreateDefaultConfig().(*ipmireceiver.Config)
	cfg.CollectionInterval = time.Second
	cfg.ExchangeTimeout = 100 * time.Millisecond
	cfg.ScrapeTimeout = 400 * time.Millisecond
	suite := 3
	cfg.BMCs = []ipmireceiver.BMCConfig{{
		Name: bmc, Address: "192.0.2.12", Username: "ro", Password: "invented", // pragma: allowlist secret
		Vendor: "supermicro", CipherSuite: &suite,
	}}
	cfg.Identity = id
	return startAndCollect(t, f, cfg)
}

func ippMetrics(t *testing.T, name string, id ippreceiver.Identity) pmetric.Metrics {
	t.Helper()
	f := ippreceiver.NewFactory()
	cfg := f.CreateDefaultConfig().(*ippreceiver.Config)
	cfg.CollectionInterval = 50 * time.Millisecond
	cfg.Timeout = 300 * time.Millisecond
	cfg.Printers = []ippreceiver.Printer{{Name: name, Endpoint: "ipp://192.0.2.50:631/ipp/print"}}
	cfg.Identity = id
	return startAndCollect(t, f, cfg)
}

const (
	pvePrefix = "/api2/json"
	pveNode   = pvePrefix + "/nodes/node1"
)

// pveRoutes is a minimal invented cluster: one running guest whose agent answers.
var pveRoutes = map[string]string{
	pvePrefix + "/cluster/resources": `{"data":[{"id":"node/node1","type":"node","node":"node1","status":"online","cpu":0.1,"maxcpu":8,"mem":1,"maxmem":2,"disk":1,"maxdisk":2,"uptime":60},` +
		`{"id":"storage/node1/local","type":"storage","node":"node1","storage":"local","status":"available","disk":100,"maxdisk":1000,"shared":0,"content":"iso","plugintype":"dir"}]}`,
	pvePrefix + "/cluster/status":                      `{"data":[{"type":"node","name":"node1","nodeid":1,"online":1,"level":"","local":1}]}`,
	pvePrefix + "/version":                             `{"data":{"version":"8.0.3","release":"8.0","repoid":"abc"}}`,
	pveNode + "/qemu":                                  `{"data":[{"vmid":100,"name":"web","status":"running"}]}`,
	pveNode + "/lxc":                                   `{"data":[]}`,
	pveNode + "/qemu/100/agent/get-osinfo":             `{"data":{"result":{"name":"Debian GNU/Linux","version":"12","pretty-name":"Debian GNU/Linux 12"}}}`,
	pveNode + "/qemu/100/agent/get-host-name":          `{"data":{"result":{"host-name":"web01"}}}`,
	pveNode + "/qemu/100/agent/network-get-interfaces": `{"data":{"result":[{"name":"eth0","ip-addresses":[{"ip-address":"192.0.2.5","ip-address-type":"ipv4","prefix":24}]}]}}`,
	pveNode + "/qemu/100/agent/get-fsinfo":             `{"data":{"result":[{"name":"sda1","mountpoint":"/","type":"ext4","used-bytes":100,"total-bytes":1000}]}}`,
}

// pveOutput runs the receiver on the metrics and the logs pipeline and returns the first batch of each.
func pveOutput(t *testing.T, id pvereceiver.Identity) (pmetric.Metrics, plog.Logs) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := pveRoutes[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	f := pvereceiver.NewFactory()
	cfg := f.CreateDefaultConfig().(*pvereceiver.Config)
	cfg.BaseURLs = []string{srv.URL}
	cfg.Resources.Enabled = true
	cfg.Resources.TokenID = "otel@pve!resources"
	cfg.Resources.TokenSecret = "invented" // pragma: allowlist secret
	cfg.Resources.CollectionInterval = 100 * time.Millisecond
	cfg.Resources.Timeout = time.Second
	cfg.Guests.Enabled = true
	cfg.Guests.TokenID = "otel@pve!guests"
	cfg.Guests.TokenSecret = "invented" // pragma: allowlist secret
	cfg.Guests.CollectionInterval = 100 * time.Millisecond
	cfg.Guests.Timeout = time.Second
	cfg.Guests.Node = "node1"
	cfg.Identity = id

	set := receivertest.NewNopSettings(f.Type())
	ms, ls := new(consumertest.MetricsSink), new(consumertest.LogsSink)
	rm, err := f.CreateMetrics(context.Background(), set, cfg, ms)
	if err != nil {
		t.Fatalf("create metrics: %v", err)
	}
	rl, err := f.CreateLogs(context.Background(), set, cfg, ls)
	if err != nil {
		t.Fatalf("create logs: %v", err)
	}
	for _, r := range []component.Component{rm, rl} {
		if err := r.Start(context.Background(), componenttest.NewNopHost()); err != nil {
			t.Fatalf("start: %v", err)
		}
	}
	defer func() {
		_ = rm.Shutdown(context.Background())
		_ = rl.Shutdown(context.Background())
	}()
	deadline := time.Now().Add(wait)
	for len(ms.AllMetrics()) == 0 || len(ls.AllLogs()) == 0 {
		if time.Now().After(deadline) {
			t.Fatalf("pve output incomplete: %d metric batches, %d log batches", len(ms.AllMetrics()), len(ls.AllLogs()))
		}
		time.Sleep(20 * time.Millisecond)
	}
	return ms.AllMetrics()[0], ls.AllLogs()[0]
}

func TestIPMIOptionsMatchTheOTTLBlock(t *testing.T) {
	const bmc, host = "bmc-1", "bmc-1-bmc"
	base := ipmiMetrics(t, bmc, ipmireceiver.Identity{})
	withOptions := ipmiMetrics(t, bmc, ipmireceiver.Identity{ServiceName: "ipmi", HostName: host})

	if got := metricResources(base)[0]["host.name"]; got != bmc {
		t.Fatalf("receiver without options sets host.name %v, want its own BMC name %q", got, bmc)
	}
	ottl := metricResources(labResourceMetrics(t, base, "ipmi", host))
	requireSame(t, "ipmi", ottl, metricResources(withOptions))
	if ottl[0]["service.name"] != "ipmi" || ottl[0]["host.name"] != host {
		t.Errorf("ipmi resource = %v", ottl[0])
	}
}

func TestIPPOptionsMatchTheOTTLBlock(t *testing.T) {
	const printer = "printer-1"
	base := ippMetrics(t, printer, ippreceiver.Identity{})
	withOptions := ippMetrics(t, printer, ippreceiver.Identity{ServiceName: "ipp", HostName: printer})

	ottl := metricResources(labResourceMetrics(t, base, "ipp", printer))
	requireSame(t, "ipp", ottl, metricResources(withOptions))
	if ottl[0]["service.name"] != "ipp" || ottl[0]["host.name"] != printer {
		t.Errorf("ipp resource = %v", ottl[0])
	}
}

func TestPVEServiceNameOnlyMatchesTheOTTLBlockForMetricsAndLogs(t *testing.T) {
	baseM, baseL := pveOutput(t, pvereceiver.Identity{})
	optM, optL := pveOutput(t, pvereceiver.Identity{ServiceName: "pve"})

	ottlM := metricResources(labResourceMetrics(t, baseM, "pve", ""))
	requireSame(t, "pve metrics", ottlM, metricResources(optM))
	requireSame(t, "pve logs", logResources(labResourceLogs(baseL, "pve", "")), logResources(optL))
	if v, ok := ottlM[0]["host.name"]; ok {
		t.Errorf("host.name = %v, want it untouched and unset", v)
	}
	if ottlM[0]["service.name"] != "pve" {
		t.Errorf("pve resource = %v", ottlM[0])
	}
}

func writeTable(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "identity.yaml")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func identityProc(t *testing.T, table, id string) ottlparity.MetricsProcessor {
	t.Helper()
	return ottlparity.ComponentMetrics(identityprocessor.NewFactory(),
		&identityprocessor.Config{TableFile: writeTable(t, table), ReceiverID: id})
}

func ottlProc(t *testing.T, service, host string) ottlparity.MetricsProcessor {
	t.Helper()
	p, err := ottlparity.OTTLTransformMetrics("resource", labBlock(service, host)...)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// snmpInput is an invented metric as the contrib snmp receiver sends it: no service.name, and
// host.name either unset or the polled address.
func snmpInput(metric string, value float64, hostAddr string) pmetric.Metrics {
	md := pmetric.NewMetrics()
	rm := md.ResourceMetrics().AppendEmpty()
	if hostAddr != "" {
		rm.Resource().Attributes().PutStr("host.name", hostAddr)
	}
	m := rm.ScopeMetrics().AppendEmpty().Metrics().AppendEmpty()
	m.SetName(metric)
	dp := m.SetEmptyGauge().DataPoints().AppendEmpty()
	dp.SetDoubleValue(value)
	dp.Attributes().PutStr("hw.type", "power_supply")
	return md
}

const snmpTable = `
- receiver_id: sw1
  service_name: snmp
  host_name: switch-1
- receiver_id: sw-noname
  service_name: snmp
`

func TestSNMPIdentityProcessorMatchesTheOTTLBlock(t *testing.T) {
	for _, hostAddr := range []string{"", "192.0.2.1"} {
		in := snmpInput("poe.budget", 1440, hostAddr)
		diffs, err := ottlparity.CompareMetrics(context.Background(),
			ottlProc(t, "snmp", "switch-1"), identityProc(t, snmpTable, "sw1"), in)
		if err != nil {
			t.Fatal(err)
		}
		ottlparity.Check(t, diffs, nil)
	}
}

func TestSNMPIdWithoutARowLeavesDataAsIfNoBlockApplied(t *testing.T) {
	in := snmpInput("poe.budget", 1440, "192.0.2.1")
	identity := func(_ context.Context, md pmetric.Metrics) (pmetric.Metrics, error) { return md, nil }

	diffs, err := ottlparity.CompareMetrics(context.Background(), identity, identityProc(t, snmpTable, "sw9"), in)
	if err != nil {
		t.Fatal(err)
	}
	ottlparity.Check(t, diffs, nil)
}

func TestSNMPRowWithAnEmptyNameDiffersFromTheOTTLBlock(t *testing.T) {
	// The lab blocks always had a name. A table row may leave host_name empty: a block with an
	// empty literal would write an empty host.name, the processor leaves the value alone.
	in := snmpInput("poe.budget", 1440, "192.0.2.1")
	emptyLiteral, err := ottlparity.OTTLTransformMetrics("resource",
		`set(attributes["service.name"], "snmp")`, `set(attributes["host.name"], "")`)
	if err != nil {
		t.Fatal(err)
	}

	diffs, err := ottlparity.CompareMetrics(context.Background(), emptyLiteral, identityProc(t, snmpTable, "sw-noname"), in)
	if err != nil {
		t.Fatal(err)
	}
	// Approved: an empty name in the table means "keep what the receiver sent".
	ottlparity.Check(t, diffs, []string{"resource[0].attr.host.name"})
}

// corpusRow is one stored identity row; the names are placeholders.
type corpusRow struct {
	id, service, host string
	metric            string
	value             float64
}

func TestStoredRowsEqualTheIdentityTheNewCodeProduces(t *testing.T) {
	ipmiRows := []corpusRow{
		{"R1", "ipmi", "bmc-1-bmc", "hw.host.power", 190.0},
		{"R2", "ipmi", "bmc-2-bmc", "hw.voltage", 3.312},
		{"R3", "ipmi", "fw-bmc", "hw.voltage", 1.528},
	}
	snmpRows := []corpusRow{
		{"R4", "snmp", "nas-1", "system.uptime", 1305355.93},
		{"R5", "snmp", "switch-1", "poe.budget", 1440.0},
		{"R6", "snmp", "wifi-ctl", "wifi.ssid.clients", 5.0},
	}
	table := ""
	for _, r := range snmpRows {
		table += fmt.Sprintf("- receiver_id: %s\n  service_name: %s\n  host_name: %s\n", r.id, r.service, r.host)
	}

	check := func(r corpusRow, attrs map[string]any, wantHost bool) {
		t.Helper()
		if attrs["service.name"] != r.service {
			t.Errorf("%s: service.name = %v, want %s", r.id, attrs["service.name"], r.service)
		}
		got, has := attrs["host.name"]
		if wantHost && got != r.host || !wantHost && has {
			t.Errorf("%s: host.name = %v (set %v), want %q", r.id, got, has, r.host)
		}
	}

	for _, r := range ipmiRows {
		bmc := r.host[:len(r.host)-len("-bmc")]
		md := ipmiMetrics(t, bmc, ipmireceiver.Identity{ServiceName: r.service, HostName: r.host})
		check(r, metricResources(md)[0], true)
	}
	for _, r := range snmpRows {
		out, err := identityProc(t, table, r.id)(context.Background(), snmpInput(r.metric, r.value, ""))
		if err != nil {
			t.Fatal(err)
		}
		check(r, metricResources(out)[0], true)
		if out.ResourceMetrics().At(0).ScopeMetrics().At(0).Metrics().At(0).Name() != r.metric {
			t.Errorf("%s: metric name changed", r.id)
		}
	}
	r7 := corpusRow{"R7", "ipp", "printer-1", "printer.ipp.state", 1.0}
	check(r7, metricResources(ippMetrics(t, "printer-1", ippreceiver.Identity{ServiceName: "ipp", HostName: "printer-1"}))[0], true)

	r8 := corpusRow{"R8", "pve", "", "pve.resource.disk.usage", 0.0}
	m, _ := pveOutput(t, pvereceiver.Identity{ServiceName: "pve"})
	check(r8, metricResources(m)[0], false)
}
