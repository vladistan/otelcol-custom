// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package logshapeprocessor

import (
	"strings"
	"testing"
)

// Every address below is from the documentation ranges and every line is invented.
const (
	cronListedAddr   = "192.0.2.7"
	cronUnlistedAddr = "192.0.2.8"
	cronMailLine     = "(root) MAIL (mailed 12 bytes of output but got status 0x0001)"
)

func cronSourcesConfig(drop bool, sources ...string) *Config {
	cfg := cronDropConfig(drop)
	cfg.Cron.Sources = sources
	return cfg
}

func fromPeer(body, addr, service string) input {
	in := input{body: body, attrs: map[string]any{}, resource: map[string]any{}}
	if addr != "" {
		in.attrs["net.peer.ip"] = addr
	}
	if service != "" {
		in.resource["service.name"] = service
	}
	return in
}

func TestCronSources_ALoneParenFromAListedAddress_IsDroppedWhateverTheService(t *testing.T) {
	for _, service := range []string{"sshd", "cron", ""} {
		if !cronServiceDrops(t, cronSourcesConfig(true, cronListedAddr), fromPeer(")", cronListedAddr, service)) {
			t.Errorf("a lone paren from a listed address with service %q was kept", service)
		}
	}
}

func TestCronSources_AMailLineFromAListedAddress_IsDroppedWithoutTheCronService(t *testing.T) {
	if !cronServiceDrops(t, cronSourcesConfig(true, cronListedAddr), fromPeer(cronMailLine, cronListedAddr, "sshd")) {
		t.Error("a MAIL line from a listed address was kept")
	}
}

func TestCronSources_AMailLineFromAnotherAddress_IsKeptEvenForTheCronService(t *testing.T) {
	for _, service := range []string{"", "/usr/sbin/cron"} {
		if cronServiceDrops(t, cronSourcesConfig(true, cronListedAddr), fromPeer(cronMailLine, cronUnlistedAddr, service)) {
			t.Errorf("a MAIL line from an unlisted address with service %q was dropped", service)
		}
	}
}

func TestCronSources_ARecordWithNoPeerAddress_IsKept(t *testing.T) {
	for _, line := range []string{")", cronMailLine} {
		if cronServiceDrops(t, cronSourcesConfig(true, cronListedAddr), fromPeer(line, "", "/usr/sbin/cron")) {
			t.Errorf("%q with no net.peer.ip was dropped", line)
		}
	}
}

// With sources set the lone paren is held to the list as before; the list-free rule is for sources empty.
func TestCronSources_ALoneParenFromAnUnlistedAddress_IsKept(t *testing.T) {
	for _, service := range []string{"sshd", "/usr/sbin/cron", ""} {
		if cronServiceDrops(t, cronSourcesConfig(true, cronListedAddr), fromPeer(")", cronUnlistedAddr, service)) {
			t.Errorf("a lone paren from an unlisted address with service %q was dropped", service)
		}
	}
}

func TestCronSources_AParenWithATrailingSpace_IsKept(t *testing.T) {
	if cronServiceDrops(t, cronSourcesConfig(true, cronListedAddr), fromPeer(") ", cronListedAddr, "cron")) {
		t.Error("a paren with a trailing space was dropped")
	}
}

func TestCronSources_ATaggedParenFromAListedAddress_IsKept(t *testing.T) {
	if cronServiceDrops(t, cronSourcesConfig(true, cronListedAddr), fromPeer("cron: )", cronListedAddr, "")) {
		t.Error("the text `cron: )` was dropped")
	}
}

func TestCronSources_ATaggedMailLineFromAListedAddress_IsDropped(t *testing.T) {
	if !cronServiceDrops(t, cronSourcesConfig(true, cronListedAddr), fromPeer("cron: "+cronMailLine, cronListedAddr, "")) {
		t.Error("a tagged MAIL line from a listed address was kept")
	}
	if cronServiceDrops(t, cronSourcesConfig(true, cronListedAddr), fromPeer("cron: "+cronMailLine, cronUnlistedAddr, "")) {
		t.Error("a tagged MAIL line from an unlisted address was dropped")
	}
}

func TestCronSources_AWrappedParenFromAListedAddress_IsDroppedAfterTheSyslogBranch(t *testing.T) {
	in := input{
		body:  "1 2026-01-01T00:00:00Z host-a /usr/sbin/cron 42 - - )",
		attrs: map[string]any{"priority": "78", "net.peer.ip": cronListedAddr},
	}

	if !cronServiceDrops(t, cronSourcesConfig(true, cronListedAddr), in) {
		t.Error("a wrapped lone paren from a listed address was kept")
	}
}

func TestCronSources_ADroppedRecord_IsCountedAsSampledOutForCron(t *testing.T) {
	h := newHarness(t, cronSourcesConfig(true, cronListedAddr))

	if err := h.proc.ConsumeLogs(t.Context(), fromPeer(")", cronListedAddr, "sshd").logs()); err != nil {
		t.Fatal(err)
	}

	if got := h.counter(sampledOutMetric, "format"); got["cron"] != 1 {
		t.Errorf("sampled_out = %v", got)
	}
}

func TestCronSources_WithDropOff_NothingIsDropped(t *testing.T) {
	if cronServiceDrops(t, cronSourcesConfig(false, cronListedAddr), fromPeer(")", cronListedAddr, "cron")) {
		t.Error("a record was dropped with drop off")
	}
}

func TestCronSources_Empty_KeepsTheServiceRuleAndIgnoresThePeerAddress(t *testing.T) {
	cfg := cronSourcesConfig(true)

	if !cronServiceDrops(t, cfg, fromPeer(cronMailLine, cronUnlistedAddr, "/usr/sbin/cron")) {
		t.Error("a MAIL line from the cron service was kept with sources empty")
	}
	if !cronServiceDrops(t, cfg, fromPeer(")", cronListedAddr, "sshd")) {
		t.Error("a lone paren from another service was kept with sources empty")
	}
	if cronServiceDrops(t, cfg, fromPeer(cronMailLine, cronListedAddr, "sshd")) {
		t.Error("a MAIL line from another service was dropped with sources empty")
	}
}

func TestCronSources_ARangeEntry_FailsTheConfigValidationAndNamesTheEntry(t *testing.T) {
	cfg := cronSourcesConfig(true, cronListedAddr, "192.0.2.0/24")

	err := cfg.Validate()

	if err == nil || !strings.Contains(err.Error(), "192.0.2.0/24") || !strings.Contains(err.Error(), "cron.sources") {
		t.Errorf("Validate = %v, want an error that names cron.sources and the entry", err)
	}
}

func TestCronSources_AnEmptyEntry_FailsTheConfigValidation(t *testing.T) {
	err := cronSourcesConfig(true, "").Validate()

	if err == nil || !strings.Contains(err.Error(), "cron.sources") {
		t.Errorf("Validate = %v", err)
	}
}

func TestCronSources_ExactAddresses_PassTheConfigValidation(t *testing.T) {
	if err := cronSourcesConfig(true, cronListedAddr, "2001:db8::7").Validate(); err != nil {
		t.Errorf("Validate = %v", err)
	}
}
