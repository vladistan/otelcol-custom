// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// Package gatewayparity compares three gateway OTTL blocks with the logshape rules that replace them:
// the syslog host fallback, the cron mail filter and the container name from the Kubernetes name.
package gatewayparity

import (
	"context"
	"testing"

	"go.opentelemetry.io/collector/pdata/plog"

	"github.com/vladistan/otelcol-custom/processor/logshapeprocessor"
	"github.com/vladistan/otelcol-custom/test/ottlparity"
)

// INVENTED inputs throughout: names are made up.
func newLogs(res map[string]any, attrs map[string]any, body string) plog.Logs {
	ld := plog.NewLogs()
	rl := ld.ResourceLogs().AppendEmpty()
	_ = rl.Resource().Attributes().FromRaw(res)
	lr := rl.ScopeLogs().AppendEmpty().LogRecords().AppendEmpty()
	lr.Body().SetStr(body)
	_ = lr.Attributes().FromRaw(attrs)
	return ld
}

func shape(t *testing.T, mutate func(*logshapeprocessor.Config)) ottlparity.LogsProcessor {
	t.Helper()
	f := logshapeprocessor.NewFactory()
	cfg := f.CreateDefaultConfig()
	if mutate != nil {
		mutate(cfg.(*logshapeprocessor.Config))
	}
	return ottlparity.ComponentLogs(f, cfg)
}

func diff(t *testing.T, oldP, newP ottlparity.LogsProcessor, in plog.Logs, approved []string) {
	t.Helper()
	diffs, err := ottlparity.Compare(context.Background(), oldP, newP, in)
	if err != nil {
		t.Fatal(err)
	}
	ottlparity.Check(t, diffs, approved)
}

// The statement as the gateway ran it (group b of the OTTL inventory).
const hostStatement = `set(resource.attributes["host.name"], attributes["net.peer.name"]) where attributes["net.peer.name"] != nil and (resource.attributes["host.name"] == nil or resource.attributes["host.name"] == "" or IsMatch(resource.attributes["host.name"], ":$"))`

func TestParity_SyslogHostFromPeer(t *testing.T) {
	oldP, err := ottlparity.OTTLTransformLogs(hostStatement)
	if err != nil {
		t.Fatal(err)
	}
	// The syslog branch also tags and gives a level to the unparsed record; only host.name must match.
	rec := "resource[0].scope[0].record[0]"
	approved := []string{rec + ".attr.log.source", rec + ".attr.log.record.original", rec + ".attr.vstan.syslog.parse_error", rec + ".severity", rec + ".severity_number"}
	for _, host := range []any{nil, "", "sshd:", "relay-1"} {
		res := map[string]any{}
		if host != nil {
			res["host.name"] = host
		}
		in := newLogs(res, map[string]any{"priority": "13", "net.peer.name": "peer-a.example.test"}, "not a syslog line")
		diff(t, oldP, shape(t, nil), in, approved)
	}
}

// The condition of the gateway filter that dropped the firewall cron mail lines (condition text as
// run; the peer address is the documentation address 192.0.2.7). The harness filter drops the
// records the condition matches, so the test compares which records each side keeps.
//
// The old filter differs from `cron.drop` with `sources` empty in three ways, which the tests below state:
//   - A MAIL line or a lone ")" from another host is dropped by the option and kept by the filter,
//     because the option has no source check; this is approved.
//   - The option reads the text after the "cron: " tag, so "cron: )" is dropped and the filter kept it.
//   - A MAIL line with no tag needs a cron service.name, so the option keeps such a line of another
//     service and the filter dropped it.
//
// A lone ")" of any service is dropped by both. The option applies to the whole pipeline it is
// configured in, so give it a pipeline of its own.
const cronCondition = `attributes["net.peer.ip"] == "192.0.2.7" and (IsMatch(body, "MAIL \\(mailed .* bytes of output but got status") or body == ")")`

func kept(t *testing.T, p ottlparity.LogsProcessor, in plog.Logs) bool {
	t.Helper()
	out, err := p(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	return out.LogRecordCount() > 0
}

const cronMail = "(root) MAIL (mailed 12 bytes of output but got status 0x0001)"

// INVENTED bodies in the shapes cron writes. The tagged forms are what the shaper claims; the
// untagged forms are the same text without the "cron: " tag, from the service /usr/sbin/cron.
// new is kept with the option on and sources empty; withSources is kept with sources set to the filter address.
var cronCases = []struct {
	name                      string
	peer, body                string
	svc                       string // service.name; empty means /usr/sbin/cron
	oldKept, new, withSources bool
	reason                    string
}{
	{"mail form", "192.0.2.7", "cron: " + cronMail, "", false, false, false, ""},
	{"mail form without tag", "192.0.2.7", cronMail, "", false, false, false, ""},
	{"lone paren", "192.0.2.7", "cron: )", "", true, false, true, "difference with sources empty: the filter compares the whole body, the option reads the text after the tag"},
	{"lone paren without tag", "192.0.2.7", ")", "", false, false, false, ""},
	{"mail form other peer", "192.0.2.8", "cron: " + cronMail, "", true, false, true, "approved with sources empty: the option has no source check"},
	{"lone paren other peer", "192.0.2.8", ")", "", true, false, true, "approved with sources empty: the option has no source check"},
	{"mail form other service", "192.0.2.7", cronMail, "sshd", false, true, false, "difference with sources empty: the option needs a cron service for an untagged line"},
	{"lone paren other service", "192.0.2.7", ")", "sshd", false, false, false, ""},
	{"ordinary cron line", "192.0.2.7", "cron: (root) CMD (/usr/local/bin/job.sh)", "", true, true, true, ""},
	{"other mail text", "192.0.2.7", "cron: (root) MAIL (mailed to root)", "", true, true, true, ""},
}

func cronInput(c int) plog.Logs {
	svc := cronCases[c].svc
	if svc == "" {
		svc = "/usr/sbin/cron"
	}
	return newLogs(map[string]any{"service.name": svc}, map[string]any{"net.peer.ip": cronCases[c].peer}, cronCases[c].body)
}

func TestParity_CronMailDrop(t *testing.T) {
	oldP, err := ottlparity.OTTLFilterLogs(cronCondition)
	if err != nil {
		t.Fatal(err)
	}
	for i, c := range cronCases {
		t.Run(c.name, func(t *testing.T) {
			if got := kept(t, oldP, cronInput(i)); got != c.oldKept {
				t.Errorf("filter kept = %v, want %v", got, c.oldKept)
			}
			if got := kept(t, shape(t, func(cfg *logshapeprocessor.Config) { cfg.Cron.Drop = true }), cronInput(i)); got != c.new {
				t.Errorf("option on kept = %v, want %v", got, c.new)
			}
			if !kept(t, shape(t, nil), cronInput(i)) {
				t.Error("option off dropped the record")
			}
		})
	}
}

// With sources set to the address of the filter, the option keeps and drops what the filter does.
func TestParity_CronMailDropWithSources(t *testing.T) {
	oldP, err := ottlparity.OTTLFilterLogs(cronCondition)
	if err != nil {
		t.Fatal(err)
	}
	withSources := func(cfg *logshapeprocessor.Config) {
		cfg.Cron.Drop = true
		cfg.Cron.Sources = []string{"192.0.2.7"}
	}
	for i, c := range cronCases {
		t.Run(c.name, func(t *testing.T) {
			if got := kept(t, shape(t, withSources), cronInput(i)); got != c.withSources {
				t.Errorf("option with sources kept = %v, want %v", got, c.withSources)
			}
			if got := kept(t, shape(t, withSources), cronInput(i)); got != kept(t, oldP, cronInput(i)) {
				t.Errorf("option with sources kept = %v, the filter kept = %v", got, !got)
			}
		})
	}
}

const containerStatement = `set(resource.attributes["container.name"], resource.attributes["k8s.container.name"]) where resource.attributes["k8s.container.name"] != nil`

func TestParity_ContainerNameFromK8sName(t *testing.T) {
	oldP, err := ottlparity.OTTLTransformLogs(containerStatement)
	if err != nil {
		t.Fatal(err)
	}
	for _, res := range []map[string]any{{"k8s.container.name": "web"}, {"k8s.pod.name": "pod-1"}} {
		diff(t, oldP, shape(t, nil), newLogs(res, nil, "plain text"), nil)
	}
}
