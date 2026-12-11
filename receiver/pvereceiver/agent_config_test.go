// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package pvereceiver

import (
	"context"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/confmap"
	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.uber.org/zap/zapcore"
	"go.yaml.in/yaml/v3"
)

const (
	agentSample     = "../../test/configs/edge-pve-agent.yaml"
	metricsDoc      = "../../docs/otel-metrics.md"
	agentTestSecret = "agent-secret" // pragma: allowlist secret
)

func agentValidConfig() *Config {
	cfg := validConfig()
	cfg.Resources.Enabled = false
	cfg.Agent.Enabled, cfg.Agent.TokenID, cfg.Agent.TokenSecret = true, "otel@pve!agent", agentTestSecret // pragma: allowlist secret
	return cfg
}

func TestAgentValidateRejectsTheThreeBadValues(t *testing.T) {
	for name, mutate := range map[string]func(*Config){
		"sweep_timeout equal to the interval": func(c *Config) { c.Agent.SweepTimeout = c.Agent.CollectionInterval },
		"sweep_timeout above the interval":    func(c *Config) { c.Agent.SweepTimeout = 2 * c.Agent.CollectionInterval },
		"max_concurrency zero":                func(c *Config) { c.Agent.MaxConcurrency = 0 },
		"max_concurrency negative":            func(c *Config) { c.Agent.MaxConcurrency = -1 },
		"retain_last_for negative":            func(c *Config) { c.Agent.RetainLastFor = -time.Hour },
	} {
		cfg := agentValidConfig()
		mutate(cfg)

		assert.Error(t, cfg.Validate(), name)
	}
}

func TestAgentValidateNamesTheKeyOfEachBadValue(t *testing.T) {
	cfg := agentValidConfig()
	cfg.Agent.SweepTimeout = cfg.Agent.CollectionInterval
	assert.ErrorContains(t, cfg.Validate(), "agent.sweep_timeout")
	cfg = agentValidConfig()
	cfg.Agent.MaxConcurrency = 0
	assert.ErrorContains(t, cfg.Validate(), "agent.max_concurrency")
	cfg = agentValidConfig()
	cfg.Agent.RetainLastFor = -1
	assert.ErrorContains(t, cfg.Validate(), "agent.retain_last_for")
}

func TestAgentValidateAcceptsTheDefaultsAndZeroRetention(t *testing.T) {
	cfg := agentValidConfig()
	assert.NoError(t, cfg.Validate())
	cfg.Agent.RetainLastFor = 0
	assert.NoError(t, cfg.Validate())
}

func TestAgentValidateIgnoresTheValuesOfADisabledScraper(t *testing.T) {
	cfg := validConfig()
	cfg.Agent.MaxConcurrency = 0
	assert.NoError(t, cfg.Validate())
}

// agentSampleConfig loads the pve receiver block of the sample as the collector would, without resolving
// ${env:...} references.
func agentSampleConfig(t *testing.T) *Config {
	t.Helper()
	raw, err := os.ReadFile(agentSample)
	require.NoError(t, err)
	var doc struct {
		Receivers map[string]map[string]any `yaml:"receivers"`
	}
	require.NoError(t, yaml.Unmarshal(raw, &doc))
	block, ok := doc.Receivers["pve"]
	require.True(t, ok, "the sample has a pve receiver")
	cfg := createDefaultConfig().(*Config)
	require.NoError(t, confmap.NewFromStringMap(block).Unmarshal(cfg))
	return cfg
}

func TestAgentSampleValidatesAndSetsTheCAFileNotInsecureSkipVerify(t *testing.T) {
	cfg := agentSampleConfig(t)

	require.NoError(t, cfg.Validate())
	assert.True(t, cfg.Agent.Enabled)
	assert.NotEmpty(t, cfg.CAFile, "the sample sets ca_file")
	assert.False(t, cfg.InsecureSkipVerify)
	assert.False(t, cfg.Resources.Enabled, "the sample holds only the agent scraper")
	assert.False(t, cfg.Guests.Enabled)
}

func TestAgentSampleTakesTheTokenFromTheEnvironmentOnly(t *testing.T) {
	raw, err := os.ReadFile(agentSample)
	require.NoError(t, err)
	cfg := agentSampleConfig(t)

	assert.Equal(t, "${env:PVE_AGENT_TOKEN}", string(cfg.Agent.TokenSecret), "no secret value in the file")
	var doc struct {
		Receivers map[string]map[string]any `yaml:"receivers"`
	}
	require.NoError(t, yaml.Unmarshal(raw, &doc))
	assert.NotContains(t, doc.Receivers["pve"], "insecure_skip_verify", "the key is not set at all")
	assert.Contains(t, string(raw), "root-only", "the file says how the token reaches the collector")
}

func TestEveryPVESampleStillValidates(t *testing.T) {
	raw, err := os.ReadFile("../../test/configs/edge-pve.yaml")
	require.NoError(t, err)
	var doc struct {
		Receivers map[string]map[string]any `yaml:"receivers"`
	}
	require.NoError(t, yaml.Unmarshal(raw, &doc))
	cfg := createDefaultConfig().(*Config)
	require.NoError(t, confmap.NewFromStringMap(doc.Receivers["pve"]).Unmarshal(cfg))

	assert.NoError(t, cfg.Validate())
}

// secretFake answers every agent call with an error text that holds the token secret.
func secretFake(t *testing.T, status int) *fakePVE {
	t.Helper()
	f := agentFake(t)
	for _, call := range []string{"100/agent/ping", "103/agent/ping", "102/agent/ping"} {
		f.set(agentPrefix+"/"+call, status, "token "+agentTestSecret+" was refused")
	}
	return f
}

func TestAgentSecretIsInNoLogLineErrorOrMetricForFailuresAnd401And403(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusBadGateway, http.StatusInternalServerError} {
		f := secretFake(t, status)
		set, logs := settingsWithLogs()
		cfg := agentOnlyConfig(f)
		sink := new(consumertest.MetricsSink)
		r, err := newReceiver(set, cfg)
		require.NoError(t, err)
		r.setMetrics(sink)

		r.sweepAgentOnce(context.Background())
		_, sweepErr := r.agent.sweep(context.Background(), time.Now())

		assert.NotContains(t, allLogText(logs), agentTestSecret, "logs, status %d", status)
		if sweepErr != nil {
			assert.NotContains(t, sweepErr.Error(), agentTestSecret, "error, status %d", status)
		}
		for _, md := range sink.AllMetrics() {
			for _, am := range agentMetrics(md) {
				for _, p := range am.points {
					for k, v := range p.attrs {
						assert.NotContains(t, k+v, agentTestSecret)
					}
				}
			}
		}
		assert.NotContains(t, fmtAny(cfg), agentTestSecret, "the config dump masks the secret")
	}
}

func fmtAny(cfg *Config) string {
	out := confmap.New()
	_ = out.Marshal(cfg)
	return strings.Join(flattenConfig(out.ToStringMap()), " ")
}

func flattenConfig(m map[string]any) []string {
	var out []string
	for k, v := range m {
		out = append(out, k)
		switch x := v.(type) {
		case map[string]any:
			out = append(out, flattenConfig(x)...)
		case string:
			out = append(out, x)
		}
	}
	return out
}

func TestAgent401LogsOneWarnAndStopsTheSweep(t *testing.T) {
	f := agentFake(t)
	f.set(agentPrefix+"/100/agent/ping", http.StatusUnauthorized, "no ticket")
	set, logs := settingsWithLogs()
	cfg := agentOnlyConfig(f)
	cfg.Agent.MaxConcurrency = 1
	r, err := newReceiver(set, cfg)
	require.NoError(t, err)
	r.setMetrics(consumertest.NewNop())

	r.sweepAgentOnce(context.Background())

	warns := logs.FilterLevelExact(zapcore.WarnLevel).All()
	require.Len(t, warns, 1)
	assert.Contains(t, warns[0].Message, "401")
	assert.Zero(t, f.countOf(agentPrefix+"/103/agent/ping"), "the sweep stopped")
}

func TestAgent403HintNamesBothPrivileges(t *testing.T) {
	f := agentFake(t)
	f.set(agentPrefix+"/100/agent/ping", http.StatusForbidden, "denied")
	set, logs := settingsWithLogs()
	r, err := newReceiver(set, agentOnlyConfig(f))
	require.NoError(t, err)
	r.setMetrics(consumertest.NewNop())

	r.sweepAgentOnce(context.Background())

	text := allLogText(logs)
	assert.Contains(t, text, "VM.Monitor")
	assert.Contains(t, text, "VM.GuestAgent.Audit")
}

// nameMapFromDoc reads the old-to-new name map of the metrics doc: metric names and label names.
func nameMapFromDoc(t *testing.T) map[string]string {
	t.Helper()
	raw, err := os.ReadFile(metricsDoc)
	require.NoError(t, err)
	_, section, ok := strings.Cut(string(raw), "#### Name map from the stopgap script\n")
	require.True(t, ok, "the doc has the name map section")
	section, _, _ = strings.Cut(section, "\n####")
	section, _, _ = strings.Cut(section, "\n## ")
	rows := regexp.MustCompile("(?m)^\\| `([a-z_]+)` \\| `([a-z._]+)` \\|")
	out := map[string]string{}
	for _, m := range rows.FindAllStringSubmatch(section, -1) {
		out[m[1]] = m[2]
	}
	require.NotEmpty(t, out)
	return out
}

// stopgapOutput is what the stopgap script printed on a PVE 9.2 node for an Ubuntu guest (103) and a
// Windows guest (500), in the Prometheus text format. The script has no node label; the address is masked.
// stopgapGuestsFake serves the guest agent answers the script read for these two guests.
const stopgapOutput = `pve_guest_agent_up{vmid="103",name="demo-vm"} 1
pve_guest_agent_ping_seconds{vmid="103",name="demo-vm"} 1.0159
pve_guest_agent_up{vmid="500",name="demo-win"} 1
pve_guest_agent_ping_seconds{vmid="500",name="demo-win"} 0.9036
pve_guest_agent_os_info{vmid="500",name="demo-win",os_id="mswindows",os_name="Windows Server 2025 Standard Evaluation",os_version="2025",kernel="26100"} 1
pve_guest_agent_os_info{vmid="103",name="demo-vm",os_id="ubuntu",os_name="Ubuntu 24.04.3 LTS",os_version="24.04",kernel="6.8.0-149-generic"} 1
pve_guest_agent_ip_info{vmid="500",name="demo-win",interface="Ethernet",ip="192.0.2.10",family="ipv4"} 1
`

// stopgapGuestsFake serves the two guests of stopgapOutput the way the guest agent answers for them.
func stopgapGuestsFake(t *testing.T) *fakePVE {
	t.Helper()
	f := newFakePVE(t, false)
	f.ok(agentPrefix, `{"data":[{"vmid":103,"name":"demo-vm","status":"running"},`+
		`{"vmid":500,"name":"demo-win","status":"running"}]}`)
	f.ok(agentPrefix+"/103/agent/ping", `{"data":{}}`)
	f.ok(agentPrefix+"/103/agent/get-osinfo", agentResult(`{"name":"Ubuntu","id":"ubuntu","version":"24.04.3 LTS (Noble Numbat)",`+
		`"version-id":"24.04","pretty-name":"Ubuntu 24.04.3 LTS","kernel-release":"6.8.0-149-generic"}`))
	f.ok(agentPrefix+"/103/agent/network-get-interfaces", agentResult(`[`+
		`{"name":"lo","ip-addresses":[{"ip-address":"127.0.0.1","ip-address-type":"ipv4","prefix":8}]}]`))
	f.ok(agentPrefix+"/500/agent/ping", `{"data":{}}`)
	f.ok(agentPrefix+"/500/agent/get-osinfo", agentResult(`{"name":"Microsoft Windows","id":"mswindows","version":"Microsoft Windows Server 2025",`+
		`"version-id":"2025","pretty-name":"Windows Server 2025 Standard Evaluation","variant":"server","kernel-release":"26100","kernel-version":"10.0"}`))
	f.ok(agentPrefix+"/500/agent/network-get-interfaces", agentResult(`[`+
		`{"name":"Ethernet","ip-addresses":[{"ip-address":"192.0.2.10","ip-address-type":"ipv4","prefix":24},`+
		`{"ip-address":"fe80::2%12","ip-address-type":"ipv6","prefix":64}]}]`))
	return f
}

var promLine = regexp.MustCompile(`^([a-z_]+)\{(.*)\} ([0-9.]+)$`)
var promLabel = regexp.MustCompile(`([a-z_]+)="([^"]*)"`)

// series is a metric name with its sorted attributes, the identity of one series.
func series(name string, attrs map[string]string) string {
	keys := make([]string, 0, len(attrs))
	for k := range attrs {
		keys = append(keys, k+"="+attrs[k])
	}
	sort.Strings(keys)
	return name + "{" + strings.Join(keys, ",") + "}"
}

// TestAgentOutputMatchesTheStopgapScriptThroughTheNameMap compares the series and values of the receiver with
// the script output. The receiver adds pve.node and pve.guest.agent.read.age; every other series, label and
// value is the same.
func TestAgentOutputMatchesTheStopgapScriptThroughTheNameMap(t *testing.T) {
	names := nameMapFromDoc(t)
	var want []string
	wantValue := map[string]float64{}
	for _, line := range strings.Split(strings.TrimSpace(stopgapOutput), "\n") {
		m := promLine.FindStringSubmatch(line)
		require.NotNil(t, m, line)
		newName, ok := names[m[1]]
		require.True(t, ok, "the doc maps %s", m[1])
		attrs := map[string]string{}
		for _, l := range promLabel.FindAllStringSubmatch(m[2], -1) {
			key, value := l[1], l[2]
			if mapped, ok := names[key]; ok {
				key = mapped
			}
			attrs[key] = value
		}
		attrs["pve.node"] = "node1"
		id := series(newName, attrs)
		want = append(want, id)
		v, err := strconv.ParseFloat(m[3], 64)
		require.NoError(t, err)
		wantValue[id] = v
	}
	sort.Strings(want)

	h := newAgent(t, stopgapGuestsFake(t), nil)
	var got []string
	for name, am := range sweepAgent(t, h) {
		if name == "pve.guest.agent.read.age" {
			continue // new in the receiver: the script has no age
		}
		for _, p := range am.points {
			id := series(name, p.attrs)
			got = append(got, id)
			if name == "pve.guest.agent.ping.duration" {
				assert.Equal(t, "s", am.unit)
				assert.Less(t, p.value, 5.0)
				continue
			}
			assert.Equal(t, wantValue[id], p.value, id)
		}
	}
	sort.Strings(got)

	assert.Equal(t, want, got)
}
