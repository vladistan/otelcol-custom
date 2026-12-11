// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package gatewayparity

import (
	"context"
	"os"
	"strings"
	"testing"

	"go.opentelemetry.io/collector/pdata/plog"

	"github.com/vladistan/otelcol-custom/processor/logshapeprocessor"
	"github.com/vladistan/otelcol-custom/test/ottlparity"
)

func gatewaySnippets(t *testing.T) (oldBlock, newBlock string) {
	t.Helper()
	doc, err := os.ReadFile("../../docs/log-shaping.md")
	if err != nil {
		t.Fatal(err)
	}
	b, err := ottlparity.MigrationBlocks(string(doc), "Gateway small items")
	if err != nil {
		t.Fatal(err)
	}
	if len(b) != 2 {
		t.Fatalf("%d blocks, want the OTTL and the replacement", len(b))
	}
	return b[0], b[1]
}

func documented(t *testing.T, newBlock, id string) ottlparity.LogsProcessor {
	t.Helper()
	f := logshapeprocessor.NewFactory()
	cfg, err := ottlparity.SnippetConfig(f, newBlock, id)
	if err != nil {
		t.Fatal(err)
	}
	return ottlparity.ComponentLogs(f, cfg)
}

func snippetOld(t *testing.T, block, id string) ottlparity.LogsProcessor {
	t.Helper()
	p, err := ottlparity.SnippetLogs(block, id)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestMigrationSnippet_GatewayBlocksAreTheComparedOTTL(t *testing.T) {
	oldBlock, _ := gatewaySnippets(t)

	for _, want := range []string{"- " + hostStatement + "\n", "- '" + cronCondition + "'\n", "- " + containerStatement + "\n"} {
		if !strings.Contains(oldBlock, want) {
			t.Errorf("the snippet lacks %s", want)
		}
	}
}

func TestMigrationSnippet_GatewayReplacementDoesWhatTheBlocksDid(t *testing.T) {
	oldBlock, newBlock := gatewaySnippets(t)
	syslog := newLogs(map[string]any{"host.name": "sshd:"}, map[string]any{"priority": "13", "net.peer.name": "peer-a.example.test"}, "not a syslog line")
	host := func(p ottlparity.LogsProcessor, in plog.Logs) string {
		out, err := p(context.Background(), in)
		if err != nil {
			t.Fatal(err)
		}
		v, _ := out.ResourceLogs().At(0).Resource().Attributes().Get("host.name")
		return v.AsString()
	}
	cp := plog.NewLogs()
	syslog.CopyTo(cp)

	oldHost := host(snippetOld(t, oldBlock, "transform/syslog_host"), syslog)
	newHost := host(documented(t, newBlock, "logshape"), cp)

	if oldHost != "peer-a.example.test" || newHost != oldHost {
		t.Errorf("host.name: OTTL %q, replacement %q", oldHost, newHost)
	}
	diff(t, snippetOld(t, oldBlock, "transform/container_name"), documented(t, newBlock, "logshape"),
		newLogs(map[string]any{"k8s.container.name": "web"}, nil, "plain text"), nil)
	for _, body := range []string{"cron: (root) MAIL (mailed 12 bytes of output but got status 0x0001)", "cron: (root) CMD (/usr/local/bin/job.sh)"} {
		in := func() plog.Logs {
			return newLogs(map[string]any{"service.name": "/usr/sbin/cron"}, map[string]any{"net.peer.ip": "192.0.2.7"}, body)
		}
		o := kept(t, snippetOld(t, oldBlock, "filter/cron_mail"), in())
		if n := kept(t, documented(t, newBlock, "logshape/firewall"), in()); n != o {
			t.Errorf("%q: filter kept %v, replacement kept %v", body, o, n)
		}
	}
}

func TestMigrationSnippet_GatewayReplacementLeavesAnUnmatchedRecordUnchanged(t *testing.T) {
	_, newBlock := gatewaySnippets(t)
	same := func(_ context.Context, in plog.Logs) (plog.Logs, error) { return in, nil }
	for _, id := range []string{"logshape", "logshape/firewall"} {
		diff(t, same, documented(t, newBlock, id), newLogs(map[string]any{"service.name": "example-app"}, nil, "plain text"), nil)
	}
}
