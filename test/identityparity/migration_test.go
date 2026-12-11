// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package identityparity

import (
	"context"
	"os"
	"strings"
	"testing"

	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/pmetric"

	"github.com/vladistan/otelcol-custom/processor/identityprocessor"
	"github.com/vladistan/otelcol-custom/receiver/ipmireceiver"
	"github.com/vladistan/otelcol-custom/receiver/ippreceiver"
	"github.com/vladistan/otelcol-custom/receiver/pvereceiver"
	"github.com/vladistan/otelcol-custom/test/ottlparity"
)

func readme(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile("../../processor/identityprocessor/README.md")
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func migrationBlocks(t *testing.T, title string, want int) []string {
	t.Helper()
	b, err := ottlparity.MigrationBlocks(readme(t), title)
	if err != nil {
		t.Fatal(err)
	}
	if len(b) != want {
		t.Fatalf("%q has %d blocks, want %d", title, len(b), want)
	}
	return b
}

func TestMigrationSnippet_ShowsTheTableByReceiverIdReadThroughTheCommonLoader(t *testing.T) {
	_, section, ok := strings.Cut(readme(t), "## Migration from OTTL\n")
	if !ok {
		t.Fatal("no migration section")
	}
	section, _, _ = strings.Cut(section, "\n### ")

	for _, want := range []string{"keyed by `receiver_id`", "common lookup loader", "`shape/lookup`", "- receiver_id: switch-a"} {
		if !strings.Contains(section, want) {
			t.Errorf("the migration section lacks %q", want)
		}
	}
}

func TestMigrationSnippet_TableAndInstancesMatchTheOTTLBlocks(t *testing.T) {
	blocks := migrationBlocks(t, "", 3)
	snippet, err := ottlparity.MigrationSnippet(readme(t))
	if err != nil {
		t.Fatal(err)
	}
	table := writeTable(t, blocks[1])
	f := identityprocessor.NewFactory()

	for _, id := range []string{"switch-a", "printer-b"} {
		oldP, err := ottlparity.SnippetMetrics(snippet, "transform/"+id)
		if err != nil {
			t.Fatal(err)
		}
		layout := strings.ReplaceAll(blocks[2], "/etc/otelcol/identity.yaml", table)
		cfg, err := ottlparity.SnippetConfig(f, layout, "identity/"+id)
		if err != nil {
			t.Fatal(err)
		}
		newP := ottlparity.ComponentMetrics(f, cfg)

		diffs, err := ottlparity.CompareMetrics(context.Background(), oldP, newP, snmpInput("poe.budget", 1440, "192.0.2.10"))

		if err != nil {
			t.Fatal(err)
		}
		ottlparity.Check(t, diffs, nil)
		for _, want := range []string{"receivers: [snmp/" + id + "], processors: [identity/" + id + ", batch]"} {
			if !strings.Contains(blocks[2], want) {
				t.Errorf("the layout lacks %q", want)
			}
		}
	}
}

func TestMigrationSnippet_ReceiverOptionsMatchTheOTTLBlocks(t *testing.T) {
	blocks := migrationBlocks(t, "Receiver options", 2)
	ottl := func(id string, md pmetric.Metrics) []map[string]any {
		p, err := ottlparity.SnippetMetrics(blocks[0], id)
		if err != nil {
			t.Fatal(err)
		}
		cp := pmetric.NewMetrics()
		md.CopyTo(cp)
		out, err := p(context.Background(), cp)
		if err != nil {
			t.Fatal(err)
		}
		return metricResources(out)
	}
	ipmiF, ippF, pveF := ipmireceiver.NewFactory(), ippreceiver.NewFactory(), pvereceiver.NewFactory()
	ipmiCfg, err := ottlparity.SnippetConfig(ipmiF, blocks[1], "ipmi")
	if err != nil {
		t.Fatal(err)
	}
	ippCfg, err := ottlparity.SnippetConfig(ippF, blocks[1], "ipp")
	if err != nil {
		t.Fatal(err)
	}
	pveCfg, err := ottlparity.SnippetConfig(pveF, blocks[1], "pve")
	if err != nil {
		t.Fatal(err)
	}

	requireSame(t, "ipmi", ottl("transform/ipmi", ipmiMetrics(t, "bmc-1", ipmireceiver.Identity{})),
		metricResources(ipmiMetrics(t, "bmc-1", ipmiCfg.(*ipmireceiver.Config).Identity)))
	requireSame(t, "ipp", ottl("transform/ipp", ippMetrics(t, "printer-1", ippreceiver.Identity{})),
		metricResources(ippMetrics(t, "printer-1", ippCfg.(*ippreceiver.Config).Identity)))
	baseM, baseL := pveOutput(t, pvereceiver.Identity{})
	optM, optL := pveOutput(t, pveCfg.(*pvereceiver.Config).Identity)
	requireSame(t, "pve metrics", ottl("transform/pve", baseM), metricResources(optM))
	logsP, err := ottlparity.SnippetLogs(blocks[0], "transform/pve")
	if err != nil {
		t.Fatal(err)
	}
	cp := plog.NewLogs()
	baseL.CopyTo(cp)
	oldL, err := logsP(context.Background(), cp)
	if err != nil {
		t.Fatal(err)
	}
	requireSame(t, "pve logs", logResources(oldL), logResources(optL))
}
