// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package logshapeprocessor

import "testing"

// INVENTED fixtures: host and peer names are made up. A record with a priority and a body that is
// not a syslog line is claimed by the syslog branch and not parsed, so the resource host decides.
func TestSyslog_PeerFillsAnEmptyOrColonEndedHostName(t *testing.T) {
	for _, host := range []any{"", "sshd:", "tag-x:"} {
		_, res := runW4(t, input{
			body:     "not a syslog line",
			attrs:    map[string]any{"priority": "13", "net.peer.name": "peer-a.example.test"},
			resource: map[string]any{"host.name": host},
		})
		if got := attrStr(t, res.Attributes(), "host.name"); got != "peer-a.example.test" {
			t.Errorf("host %q: host.name = %q, want the peer name", host, got)
		}
	}
}

func TestSyslog_PeerFillsAMissingHostName(t *testing.T) {
	_, res := runW4(t, input{
		body:  "not a syslog line",
		attrs: map[string]any{"priority": "13", "net.peer.name": "peer-a.example.test"},
	})
	if got := attrStr(t, res.Attributes(), "host.name"); got != "peer-a.example.test" {
		t.Fatalf("host.name = %q, want the peer name", got)
	}
}

func TestSyslog_AnExistingHostNameIsKeptOverThePeer(t *testing.T) {
	_, res := runW4(t, input{
		body:     "not a syslog line",
		attrs:    map[string]any{"priority": "13", "net.peer.name": "peer-a.example.test"},
		resource: map[string]any{"host.name": "relay-1"},
	})
	if got := attrStr(t, res.Attributes(), "host.name"); got != "relay-1" {
		t.Fatalf("host.name = %q, want relay-1", got)
	}
}

func TestSyslog_NoPeerLeavesTheHostNameAlone(t *testing.T) {
	_, res := runW4(t, input{
		body:     "not a syslog line",
		attrs:    map[string]any{"priority": "13"},
		resource: map[string]any{"host.name": "sshd:"},
	})
	if got := attrStr(t, res.Attributes(), "host.name"); got != "sshd:" {
		t.Fatalf("host.name = %q, want it unchanged", got)
	}
}

func cronDropConfig(drop bool) *Config {
	cfg := defaultConfig()
	cfg.Cron.Drop = drop
	return cfg
}

// INVENTED cron lines in the shapes cron writes when it mails job output.
var cronMailLines = []string{
	"cron: (root) MAIL (mailed 12 bytes of output but got status 0x0001)",
	"cron: )",
}

func TestCron_DropOn_RemovesTheTwoMailForms(t *testing.T) {
	for _, line := range cronMailLines {
		h := newHarness(t, cronDropConfig(true))
		if err := h.proc.ConsumeLogs(t.Context(), input{body: line}.logs()); err != nil {
			t.Fatal(err)
		}
		for _, ld := range h.sink.AllLogs() {
			if ld.LogRecordCount() != 0 {
				t.Errorf("%q was not dropped", line)
			}
		}
	}
}

func TestCron_DropOn_KeepsOtherCronRecords(t *testing.T) {
	h := newHarness(t, cronDropConfig(true))
	lr, _ := h.run(input{body: "cron: (root) CMD (/usr/local/bin/backup.sh)"})
	w4Body(t, lr, "(root) CMD (/usr/local/bin/backup.sh)")
}

// INVENTED lines: other MAIL texts and a padded ")" are not the two mail forms.
func TestCron_DropOn_KeepsOtherMailTexts(t *testing.T) {
	for _, line := range []string{"cron: (root) MAIL (mailed 12 bytes)", "cron: (root) MAIL (mailed to root)", "cron: ) ", "cron: x)"} {
		h := newHarness(t, cronDropConfig(true))
		lr, _ := h.run(input{body: line})
		if lr.Body().Str() == "" {
			t.Errorf("%q was dropped", line)
		}
	}
}

// INVENTED: untagged syslog rows of the cron service, as the receiver makes them (no tag attribute).
func cronServiceDrops(t *testing.T, cfg *Config, in input) bool {
	t.Helper()
	h := newHarness(t, cfg)
	if err := h.proc.ConsumeLogs(t.Context(), in.logs()); err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, ld := range h.sink.AllLogs() {
		n += ld.LogRecordCount()
	}
	return n == 0
}

func TestCron_DropOn_ServiceNameDropsUntaggedMailForms(t *testing.T) {
	for _, svc := range []string{"/usr/sbin/cron", "cron", "my-cron"} {
		for _, line := range []string{"(root) MAIL (mailed 12 bytes of output but got status 0x0001)", ")"} {
			res := input{body: line, resource: map[string]any{"service.name": svc}}
			if !cronServiceDrops(t, cronDropConfig(true), res) {
				t.Errorf("%q from %q was kept with drop on", line, svc)
			}
			rec := input{body: line, attrs: map[string]any{"service.name": svc}}
			if !cronServiceDrops(t, cronDropConfig(true), rec) {
				t.Errorf("%q from record service %q was kept with drop on", line, svc)
			}
			if cronServiceDrops(t, cronDropConfig(false), res) {
				t.Errorf("%q from %q was dropped with drop off", line, svc)
			}
		}
	}
}

func TestCron_DropOn_ServiceNameDropsAfterTheSyslogBranchSetsIt(t *testing.T) {
	in := input{body: "1 2026-01-01T00:00:00Z host-a /usr/sbin/cron 42 - - )", attrs: map[string]any{"priority": "78"}}
	if !cronServiceDrops(t, cronDropConfig(true), in) {
		t.Error("wrapped bare paren from the cron app was kept")
	}
	if cronServiceDrops(t, cronDropConfig(false), in) {
		t.Error("wrapped bare paren was dropped with drop off")
	}
}

func TestCron_DropOn_OtherServiceKeepsTheMailText(t *testing.T) {
	for _, svc := range []string{"sshd", "/usr/sbin/Cron", "crond-x", ""} {
		res := map[string]any{}
		if svc != "" {
			res["service.name"] = svc
		}
		line := "(root) MAIL (mailed 12 bytes of output but got status 0x0001)"
		if cronServiceDrops(t, cronDropConfig(true), input{body: line, resource: res}) {
			t.Errorf("%q from %q was dropped", line, svc)
		}
	}
}

// A lone ")" is dropped whatever the service, with cron.sources empty or not: the rule needs no
// other sign that the line is the tail of a split cron line.
func TestCron_DropOn_LoneParenIsDroppedFromAnyService(t *testing.T) {
	for _, svc := range []string{"sshd", "/usr/sbin/Cron", "crond-x", "app", ""} {
		res := map[string]any{}
		if svc != "" {
			res["service.name"] = svc
		}
		if !cronServiceDrops(t, cronDropConfig(true), input{body: ")", resource: res}) {
			t.Errorf("a lone paren from %q was kept with drop on", svc)
		}
		if cronServiceDrops(t, cronDropConfig(false), input{body: ")", resource: res}) {
			t.Errorf("a lone paren from %q was dropped with drop off", svc)
		}
	}
}

// Known cost of the rule: a ")" that is not the tail of a split cron line, such as the last line of
// a wrapped message of any program, is dropped as well.
func TestCron_DropOn_LoneParenOfAnotherProgramIsDroppedKnownCost(t *testing.T) {
	in := input{body: ")", resource: map[string]any{"service.name": "backup-job"}}
	if !cronServiceDrops(t, cronDropConfig(true), in) {
		t.Error("a lone paren of another program was kept")
	}
}

func TestCron_DropOn_OrdinaryLinesAreKeptWhateverTheService(t *testing.T) {
	for _, svc := range []string{"sshd", "/usr/sbin/cron", ""} {
		for _, line := range []string{"Accepted publickey for root", "(root) CMD (/usr/local/bin/backup.sh)", "(", "()", "a)", ") x"} {
			res := map[string]any{}
			if svc != "" {
				res["service.name"] = svc
			}
			if cronServiceDrops(t, cronDropConfig(true), input{body: line, resource: res}) {
				t.Errorf("%q from %q was dropped", line, svc)
			}
		}
	}
}

func TestCron_DropOn_ServiceNameKeepsOtherTexts(t *testing.T) {
	for _, line := range []string{"(root) CMD (/usr/local/bin/backup.sh)", ") ", "(root) MAIL (mailed to root)"} {
		in := input{body: line, resource: map[string]any{"service.name": "/usr/sbin/cron"}}
		if cronServiceDrops(t, cronDropConfig(true), in) {
			t.Errorf("%q was dropped", line)
		}
	}
}

func TestCron_DropOn_TaggedLineDropsWhateverTheService(t *testing.T) {
	in := input{body: "cron: )", resource: map[string]any{"service.name": "sshd"}}
	if !cronServiceDrops(t, cronDropConfig(true), in) {
		t.Error("tagged bare paren was kept")
	}
}

func TestCron_DropOff_DropsNothing(t *testing.T) {
	for _, line := range cronMailLines {
		lr, _ := newHarness(t, cronDropConfig(false)).run(input{body: line})
		if lr.Body().Str() == "" {
			t.Errorf("%q lost its body with drop off", line)
		}
	}
}

func TestContainerName_FollowsK8sContainerNameOnTheResource(t *testing.T) {
	_, res := runW4(t, input{body: "plain text", resource: map[string]any{"k8s.container.name": "web"}})
	if got := attrStr(t, res.Attributes(), "container.name"); got != "web" {
		t.Fatalf("container.name = %q, want web", got)
	}
}

func TestContainerName_NoK8sNameLeavesTheResourceAlone(t *testing.T) {
	_, res := runW4(t, input{body: "plain text", resource: map[string]any{"container.name": "own", "k8s.container.name": ""}})
	if got := attrStr(t, res.Attributes(), "container.name"); got != "own" {
		t.Fatalf("container.name = %q, want own", got)
	}
}
