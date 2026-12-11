// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package hwmapprocessor

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// The model string and host names below are invented.
const hostsFile = `
- host: "sw-lab-*"
  index_names:
    "10": "Gi1/0/10"
    "11": "Gi1/0/11"
  resource:
    hw.model: WS-C3850-48P
- host: "sw-*"
  resource:
    hw.model: OTHER-MODEL
`

func writeHosts(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "hosts.yaml")
	require.NoError(t, os.WriteFile(p, []byte(body), 0o600))
	return p
}

func hostsConfig(path string) *Config {
	return &Config{Hosts: path, Rules: []Rule{{
		Name:       "sensor",
		Match:      Match{Metric: "snmp.sensor"},
		Target:     "hw.temperature",
		Unit:       "Cel",
		IndexNames: &IndexNames{Attribute: "entity.index", Names: map[string]string{"10": "Rule Name"}},
	}}}
}

func TestHostsRowGivesNamesAndModel(t *testing.T) {
	h := newHarness(t, hostsConfig(writeHosts(t, hostsFile)))
	got := h.run(build(map[string]string{"host.name": "sw-lab-1"},
		gaugeOf("snmp.sensor", "Cel", ip(40, "entity.index", "10"), ip(41, "entity.index", "12"))))
	require.Len(t, got, 2)
	require.Equal(t, "10", got[0].attrs["hw.id"])
	require.Equal(t, "Gi1/0/10", got[0].attrs["hw.name"])
	require.Equal(t, "12", got[1].attrs["hw.name"], "an index the row does not list keeps the rule name or the index")
	require.Equal(t, "WS-C3850-48P", got[0].res["hw.model"])
}

func TestHostsFirstGlobWins(t *testing.T) {
	h := newHarness(t, hostsConfig(writeHosts(t, hostsFile)))
	got := h.run(build(map[string]string{"host.name": "sw-core"},
		gaugeOf("snmp.sensor", "Cel", ip(40, "entity.index", "10"))))
	require.Equal(t, "OTHER-MODEL", got[0].res["hw.model"])
	require.Equal(t, "Rule Name", got[0].attrs["hw.name"], "the rule map applies when the row has no entry")
}

func TestHostsNoMatchLeavesRuleShape(t *testing.T) {
	h := newHarness(t, hostsConfig(writeHosts(t, hostsFile)))
	got := h.run(build(map[string]string{"host.name": "router-1"},
		gaugeOf("snmp.sensor", "Cel", ip(40, "entity.index", "10"))))
	require.Equal(t, "Rule Name", got[0].attrs["hw.name"])
	require.NotContains(t, got[0].res, "hw.model")
}

func TestHostsRowWithoutGlobFailsValidate(t *testing.T) {
	cfg := hostsConfig(writeHosts(t, "- index_names: {\"1\": a}\n  resource: {hw.model: X}\n"))
	err := cfg.Validate()
	require.ErrorContains(t, err, "row 1 has an empty key")
}

func TestHostsFileProblemsFailValidate(t *testing.T) {
	require.Error(t, hostsConfig(filepath.Join(t.TempDir(), "missing.yaml")).Validate())
	require.ErrorContains(t, hostsConfig(writeHosts(t, "- host: a\n- host: a\n")).Validate(), "repeats the key")
	require.ErrorContains(t, hostsConfig(writeHosts(t, "- host: a\n  resource: {\"\": x}\n")).Validate(), "empty key")
}

func TestHostsEmptyFileIsValid(t *testing.T) {
	require.NoError(t, hostsConfig(writeHosts(t, "")).Validate())
}

func TestHostsUnknownRowKeyFailsValidateNamingTheFileRowAndKey(t *testing.T) {
	path := writeHosts(t, "- host: a\n- host: b\n  indx_names: {\"1\": x}\n")

	err := hostsConfig(path).Validate()

	require.ErrorContains(t, err, path)
	require.ErrorContains(t, err, "row 2")
	require.ErrorContains(t, err, `"indx_names"`)
}

func TestHostsEmptyListIsValid(t *testing.T) {
	require.NoError(t, hostsConfig(writeHosts(t, "[]\n")).Validate())
}
