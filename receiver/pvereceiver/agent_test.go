// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package pvereceiver

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

const (
	agentQemuList = `{"data":[` +
		`{"vmid":100,"name":"web","status":"running"},` +
		`{"vmid":101,"name":"old","status":"stopped"},` +
		`{"vmid":102,"name":"noagent","status":"running"},` +
		`{"vmid":103,"name":"win","status":"running"}]}`
	agentPrefix = "/api2/json/nodes/node1/qemu"
)

func agentResult(result string) string { return `{"data":{"result":` + result + `}}` }

// agentFake serves a Linux guest (100), a stopped guest (101), a guest with no agent (102) and a
// Windows guest (103).
func agentFake(t *testing.T) *fakePVE {
	t.Helper()
	f := newFakePVE(t, false)
	f.ok(agentPrefix, agentQemuList)
	f.ok(agentPrefix+"/100/agent/ping", `{"data":{}}`)
	f.ok(agentPrefix+"/100/agent/get-osinfo", agentResult(`{"name":"Debian GNU/Linux","id":"debian","version":"12 (bookworm)",`+
		`"version-id":"12","pretty-name":"Debian GNU/Linux 12 (bookworm)","kernel-release":"6.1.0-18-amd64","kernel-version":"#1 SMP","machine":"x86_64"}`))
	f.ok(agentPrefix+"/100/agent/network-get-interfaces", agentResult(`[`+
		`{"name":"lo","ip-addresses":[{"ip-address":"127.0.0.1","ip-address-type":"ipv4","prefix":8}]},`+
		`{"name":"eth0","ip-addresses":[{"ip-address":"10.0.0.5","ip-address-type":"ipv4","prefix":24},`+
		`{"ip-address":"fe80::1","ip-address-type":"ipv6","prefix":64},`+
		`{"ip-address":"2001:db8::5","ip-address-type":"ipv6","prefix":64}]},`+
		`{"name":"docker0","ip-addresses":[{"ip-address":"172.17.0.1","ip-address-type":"ipv4","prefix":16}]},`+
		`{"name":"br-3f2a","ip-addresses":[{"ip-address":"172.18.0.1","ip-address-type":"ipv4","prefix":16}]}]`))
	f.set(agentPrefix+"/102/agent/ping", http.StatusInternalServerError, "QEMU guest agent is not running")
	f.ok(agentPrefix+"/103/agent/ping", `{"data":{}}`)
	f.ok(agentPrefix+"/103/agent/get-osinfo", agentResult(`{"name":"Microsoft Windows","id":"mswindows","version":"Server 2022",`+
		`"version-id":"2022","pretty-name":"Windows Server 2022 Standard","kernel-release":"20348","kernel-version":"10.0 (Build 20348)"}`))
	f.ok(agentPrefix+"/103/agent/network-get-interfaces", agentResult(`[`+
		`{"name":"Ethernet 2","ip-addresses":[{"ip-address":"192.0.2.7","ip-address-type":"ipv4","prefix":24},`+
		`{"ip-address":"169.254.1.2","ip-address-type":"ipv4","prefix":16},`+
		`{"ip-address":"fe80::2%12","ip-address-type":"ipv6","prefix":64}]}]`))
	return f
}

type agentHarness struct {
	s    *agentScraper
	logs *observer.ObservedLogs
}

func newAgent(t *testing.T, f *fakePVE, mutate func(*Config)) *agentHarness {
	t.Helper()
	cfg := validConfig()
	cfg.BaseURLs = []string{f.url()}
	cfg.Agent.Enabled = true
	cfg.Agent.TokenID = "otel@pve!agent"
	cfg.Agent.TokenSecret = "agent-secret" // pragma: allowlist secret
	cfg.Agent.Node = "node1"
	cfg.Agent.Timeout = time.Second
	if mutate != nil {
		mutate(cfg)
	}
	c, err := newAPIClient(cfg, cfg.Agent.TokenID, cfg.Agent.TokenSecret)
	require.NoError(t, err)
	core, logs := observer.New(zapcore.DebugLevel)
	return &agentHarness{s: newAgentScraper(zap.New(core), cfg, c, "node1"), logs: logs}
}

// agentPoint is one data point of a metric with its attributes as strings.
type agentPoint struct {
	value float64
	attrs map[string]string
}

type agentMetric struct {
	unit   string
	gauge  bool
	points []agentPoint
}

func agentMetrics(md pmetric.Metrics) map[string]*agentMetric {
	out := map[string]*agentMetric{}
	for _, rm := range md.ResourceMetrics().All() {
		for _, sm := range rm.ScopeMetrics().All() {
			for _, m := range sm.Metrics().All() {
				am := &agentMetric{unit: m.Unit(), gauge: m.Type() == pmetric.MetricTypeGauge}
				for _, dp := range m.Gauge().DataPoints().All() {
					p := agentPoint{value: dp.DoubleValue(), attrs: map[string]string{}}
					for k, v := range dp.Attributes().All() {
						p.attrs[k] = v.AsString()
					}
					am.points = append(am.points, p)
				}
				out[m.Name()] = am
			}
		}
	}
	return out
}

// forVMID returns the points of the metric that belong to one guest.
func (m *agentMetric) forVMID(vmid int) []agentPoint {
	if m == nil {
		return nil
	}
	var out []agentPoint
	for _, p := range m.points {
		if p.attrs["pve.vmid"] == strconv.Itoa(vmid) {
			out = append(out, p)
		}
	}
	return out
}

func sweepAgent(t *testing.T, h *agentHarness) map[string]*agentMetric {
	t.Helper()
	md, err := h.s.sweep(context.Background(), time.Now())
	require.NoError(t, err)
	return agentMetrics(md)
}

func TestAgent_RunningGuestGivesTheFiveMetricsWithTheirUnitsAndAttributes(t *testing.T) {
	h := newAgent(t, agentFake(t), nil)

	m := sweepAgent(t, h)

	for name, unit := range map[string]string{
		"pve.guest.agent.up": "1", "pve.guest.agent.ping.duration": "s", "pve.guest.agent.os.info": "1",
		"pve.guest.agent.ip.info": "1", "pve.guest.agent.read.age": "s",
	} {
		require.Contains(t, m, name)
		assert.True(t, m[name].gauge, "%s is a gauge", name)
		assert.Equal(t, unit, m[name].unit, name)
	}
	base := map[string]string{"pve.vmid": "100", "pve.node": "node1", "name": "web"}
	up := m["pve.guest.agent.up"].forVMID(100)
	require.Len(t, up, 1)
	assert.Equal(t, 1.0, up[0].value)
	assert.Equal(t, base, up[0].attrs)

	ping := m["pve.guest.agent.ping.duration"].forVMID(100)
	require.Len(t, ping, 1)
	assert.GreaterOrEqual(t, ping[0].value, 0.0)
	assert.Less(t, ping[0].value, 5.0)

	osInfo := m["pve.guest.agent.os.info"].forVMID(100)
	require.Len(t, osInfo, 1)
	assert.Equal(t, 1.0, osInfo[0].value)
	assert.Equal(t, map[string]string{
		"pve.vmid": "100", "pve.node": "node1", "name": "web",
		"os.id": "debian", "os.name": "Debian GNU/Linux 12 (bookworm)", "os.version": "12", "kernel": "6.1.0-18-amd64",
	}, osInfo[0].attrs)

	age := m["pve.guest.agent.read.age"].forVMID(100)
	require.Len(t, age, 1)
	assert.Equal(t, 0.0, age[0].value, "a full read has age 0")
	assert.Equal(t, base, age[0].attrs)
}

func TestAgent_IPInfoHasOnePointPerAddressWithInterfaceAndFamily(t *testing.T) {
	h := newAgent(t, agentFake(t), nil)

	m := sweepAgent(t, h)

	var got []string
	for _, p := range m["pve.guest.agent.ip.info"].forVMID(100) {
		assert.Equal(t, 1.0, p.value)
		got = append(got, fmt.Sprintf("%s/%s/%s", p.attrs["interface"], p.attrs["ip"], p.attrs["family"]))
		assert.Equal(t, "web", p.attrs["name"])
	}
	assert.Equal(t, []string{"eth0/10.0.0.5/ipv4", "eth0/2001:db8::5/ipv6"}, got,
		"loopback, link-local, docker0 and br-* give no series")
}

func TestAgent_StoppedAndUnlistedGuestsEmitNothingAndAreNotProbed(t *testing.T) {
	f := agentFake(t)
	h := newAgent(t, f, nil)

	m := sweepAgent(t, h)

	for _, vmid := range []int{101, 999} {
		for name, am := range m {
			assert.Empty(t, am.forVMID(vmid), "%s of guest %d", name, vmid)
		}
	}
	assert.Zero(t, f.countOf(agentPrefix+"/101/agent/ping"))
}

func TestAgent_AgentNotRunningGivesUpZeroNoPingDurationNoReadsAndNoWarn(t *testing.T) {
	f := agentFake(t)
	h := newAgent(t, f, nil)

	m := sweepAgent(t, h)

	up := m["pve.guest.agent.up"].forVMID(102)
	require.Len(t, up, 1)
	assert.Equal(t, 0.0, up[0].value)
	assert.Empty(t, m["pve.guest.agent.ping.duration"].forVMID(102))
	assert.Empty(t, m["pve.guest.agent.os.info"].forVMID(102))
	assert.Zero(t, f.countOf(agentPrefix+"/102/agent/get-osinfo"))
	assert.Empty(t, h.logs.FilterLevelExact(zapcore.WarnLevel).All(), "agent not running is not a warning")
}

func TestAgent_OtherPingFailureGivesUpZeroAndOneWarnOnEntry(t *testing.T) {
	f := agentFake(t)
	f.set(agentPrefix+"/100/agent/ping", http.StatusBadGateway, "bad gateway")
	h := newAgent(t, f, nil)

	first := sweepAgent(t, h)
	sweepAgent(t, h)

	up := first["pve.guest.agent.up"].forVMID(100)
	require.Len(t, up, 1)
	assert.Equal(t, 0.0, up[0].value)
	warns := h.logs.FilterLevelExact(zapcore.WarnLevel).All()
	require.Len(t, warns, 1, "one warning when the guest enters the failing state")
	assert.EqualValues(t, 100, warns[0].ContextMap()["vmid"])

	f.ok(agentPrefix+"/100/agent/ping", `{"data":{}}`)
	sweepAgent(t, h)
	f.set(agentPrefix+"/100/agent/ping", http.StatusBadGateway, "bad gateway")
	sweepAgent(t, h)
	assert.Len(t, h.logs.FilterLevelExact(zapcore.WarnLevel).All(), 2, "a new failure after a good ping warns again")
}

func TestAgent_WindowsShapedOSInfoGivesTheAttributesAndFiltersLinkLocal(t *testing.T) {
	h := newAgent(t, agentFake(t), nil)

	m := sweepAgent(t, h)

	osInfo := m["pve.guest.agent.os.info"].forVMID(103)
	require.Len(t, osInfo, 1)
	assert.Equal(t, map[string]string{
		"pve.vmid": "103", "pve.node": "node1", "name": "win",
		"os.id": "mswindows", "os.name": "Windows Server 2022 Standard", "os.version": "2022", "kernel": "20348",
	}, osInfo[0].attrs)
	ips := m["pve.guest.agent.ip.info"].forVMID(103)
	require.Len(t, ips, 1, "169.254.x.x and fe80:: are link-local")
	assert.Equal(t, "Ethernet 2", ips[0].attrs["interface"])
	assert.Equal(t, "192.0.2.7", ips[0].attrs["ip"])
}

func TestAgent_ExcludeInterfacesAreGlobPatternsAndReplaceTheDefaults(t *testing.T) {
	h := newAgent(t, agentFake(t), func(c *Config) { c.Agent.ExcludeInterfaces = []string{"eth*"} })

	m := sweepAgent(t, h)

	var names []string
	for _, p := range m["pve.guest.agent.ip.info"].forVMID(100) {
		names = append(names, p.attrs["interface"])
	}
	assert.NotContains(t, names, "eth0")
	assert.Contains(t, names, "docker0", "the list replaces the defaults")
	assert.Contains(t, names, "br-3f2a")
}

func TestAgent_MaxAddressesPerGuestKeepsTheFirstOnesInOrder(t *testing.T) {
	h := newAgent(t, agentFake(t), func(c *Config) { c.Agent.MaxAddressesPerGuest = 1 })

	m := sweepAgent(t, h)

	ips := m["pve.guest.agent.ip.info"].forVMID(100)
	require.Len(t, ips, 1)
	assert.Equal(t, "10.0.0.5", ips[0].attrs["ip"], "sorted by interface, then address")
}

func TestAgent_AnAuthErrorStopsTheSweepAndIsReturned(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		f := agentFake(t)
		f.set(agentPrefix+"/100/agent/ping", status, "denied")
		h := newAgent(t, f, func(c *Config) { c.Agent.MaxConcurrency = 1 })

		_, err := h.s.sweep(context.Background(), time.Now())

		assert.True(t, isAuthError(err), "status %d: %v", status, err)
		assert.Zero(t, f.countOf(agentPrefix+"/103/agent/ping"), "the sweep stopped at the first refusal")
	}
}

func TestAgent_PingIsAPostAndTheListAndReadsAreGets(t *testing.T) {
	f := agentFake(t)
	h := newAgent(t, f, nil)

	sweepAgent(t, h)

	hits, methods := f.hitList(), f.methodList()
	require.Len(t, methods, len(hits))
	for i, hit := range hits {
		want := http.MethodGet
		if hit == agentPrefix+"/100/agent/ping" || hit == agentPrefix+"/102/agent/ping" || hit == agentPrefix+"/103/agent/ping" {
			want = http.MethodPost
		}
		assert.Equal(t, want, methods[i], hit)
	}
}

func TestAgent_ListFailureIsAnErrorWithNoMetrics(t *testing.T) {
	f := newFakePVE(t, false)
	f.set(agentPrefix, http.StatusInternalServerError, "boom")
	h := newAgent(t, f, nil)

	md, err := h.s.sweep(context.Background(), time.Now())

	require.Error(t, err)
	assert.Zero(t, md.MetricCount())
}

func TestAgent_ACancelledSweepReturnsTheContextErrorAndNoFalseUpZero(t *testing.T) {
	f := agentFake(t)
	f.delay, f.delayOnly = 400*time.Millisecond, "/agent/ping"
	h := newAgent(t, f, func(c *Config) { c.Agent.Timeout = 5 * time.Second })
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()

	md, err := h.s.sweep(ctx, time.Now())

	require.ErrorIs(t, err, context.DeadlineExceeded)
	for _, p := range agentMetrics(md)["pve.guest.agent.up"].forVMID(100) {
		assert.NotEqual(t, 0.0, p.value, "a cancelled sweep says nothing about the agent")
	}
	assert.Empty(t, h.logs.FilterLevelExact(zapcore.WarnLevel).All())
}

func TestAgent_AMalformedReadWarnsOnceAndSkipsOnlyThatSeries(t *testing.T) {
	f := agentFake(t)
	f.ok(agentPrefix+"/100/agent/get-osinfo", agentResult(`"not an object"`))
	h := newAgent(t, f, nil)

	first := sweepAgent(t, h)
	sweepAgent(t, h)

	assert.Empty(t, first["pve.guest.agent.os.info"].forVMID(100))
	assert.Empty(t, first["pve.guest.agent.read.age"].forVMID(100), "the read was not whole")
	assert.NotEmpty(t, first["pve.guest.agent.ip.info"].forVMID(100))
	assert.Len(t, h.logs.FilterLevelExact(zapcore.WarnLevel).All(), 1, "one warning for a payload that cannot be read")
}

// manyGuestsFake serves n running guests (vmid 1..n) whose ping answers after delay.
func manyGuestsFake(t *testing.T, n int, delay time.Duration) *fakePVE {
	t.Helper()
	f := newFakePVE(t, false)
	var list string
	for vmid := 1; vmid <= n; vmid++ {
		if vmid > 1 {
			list += ","
		}
		list += fmt.Sprintf(`{"vmid":%d,"name":"vm%d","status":"running"}`, vmid, vmid)
		f.ok(fmt.Sprintf("%s/%d/agent/ping", agentPrefix, vmid), `{"data":{}}`)
		f.ok(fmt.Sprintf("%s/%d/agent/get-osinfo", agentPrefix, vmid), agentResult(`{"name":"Linux","id":"linux","version-id":"1","kernel-release":"6"}`))
		f.ok(fmt.Sprintf("%s/%d/agent/network-get-interfaces", agentPrefix, vmid), agentResult(`[]`))
	}
	f.ok(agentPrefix, `{"data":[`+list+`]}`)
	f.delay, f.delayOnly = delay, "/agent/ping"
	return f
}

func upValues(m map[string]*agentMetric, n int) map[int]float64 {
	out := map[int]float64{}
	for vmid := 1; vmid <= n; vmid++ {
		if p := m["pve.guest.agent.up"].forVMID(vmid); len(p) == 1 {
			out[vmid] = p[0].value
		}
	}
	return out
}

func TestAgent_InFlightCallsNeverExceedMaxConcurrency(t *testing.T) {
	f := manyGuestsFake(t, 8, 60*time.Millisecond)
	h := newAgent(t, f, func(c *Config) { c.Agent.MaxConcurrency = 2 })

	m := sweepAgent(t, h)

	assert.Equal(t, 2, f.maxConcurrent(), "the pool of two runs two probes at once, never more")
	for vmid, up := range upValues(m, 8) {
		assert.Equal(t, 1.0, up, "guest %d", vmid)
	}
}

func TestAgent_AHungGuestNeverDelaysTheSweepPastTheSweepTimeout(t *testing.T) {
	f := manyGuestsFake(t, 4, 0)
	f.mu.Lock()
	f.delay, f.delayOnly = 10*time.Second, "/2/agent/ping"
	f.mu.Unlock()
	h := newAgent(t, f, func(c *Config) {
		c.Agent.Timeout, c.Agent.SweepTimeout = 5*time.Second, 300*time.Millisecond
	})
	began := time.Now()

	md, err := h.s.sweep(context.Background(), began)

	require.NoError(t, err)
	assert.Less(t, time.Since(began), 2*time.Second, "the sweep ends at its deadline, not at the hung call")
	up := upValues(agentMetrics(md), 4)
	assert.Equal(t, map[int]float64{1: 1, 2: 0, 3: 1, 4: 1}, up, "the hung guest reports up 0, the others are read")
	assert.Empty(t, agentMetrics(md)["pve.guest.agent.ping.duration"].forVMID(2))
}

func TestAgent_GuestsNotStartedAtTheDeadlineReportUpZero(t *testing.T) {
	f := manyGuestsFake(t, 3, 200*time.Millisecond)
	h := newAgent(t, f, func(c *Config) {
		c.Agent.MaxConcurrency, c.Agent.SweepTimeout = 1, 300*time.Millisecond
	})

	md, err := h.s.sweep(context.Background(), time.Now())

	require.NoError(t, err)
	assert.Equal(t, map[int]float64{1: 1, 2: 0, 3: 0}, upValues(agentMetrics(md), 3),
		"the guest cut at the deadline and the one never started report up 0")
}

func TestAgent_AProbeStillRunningAtTheNextSweepIsSkippedWithUpZero(t *testing.T) {
	f := manyGuestsFake(t, 2, 0)
	h := newAgent(t, f, func(c *Config) { c.Agent.SweepTimeout = 100 * time.Millisecond })
	release := make(chan struct{})
	started := make(chan int, 4)
	h.s.ping = func(ctx context.Context, vmid int) error {
		if vmid == 1 {
			started <- vmid
			<-release // ignores the context: a call that outlives its sweep
			return nil
		}
		return h.s.pingGuest(ctx, vmid)
	}

	first, err := h.s.sweep(context.Background(), time.Now())
	require.NoError(t, err)
	second, err := h.s.sweep(context.Background(), time.Now())
	require.NoError(t, err)
	close(release)

	assert.Equal(t, map[int]float64{1: 0, 2: 1}, upValues(agentMetrics(first), 2))
	assert.Equal(t, map[int]float64{1: 0, 2: 1}, upValues(agentMetrics(second), 2))
	assert.Len(t, started, 1, "the second sweep did not start another probe of guest 1")
}

func TestAgent_ConcurrencyAndSweepDefaults(t *testing.T) {
	cfg := createDefaultConfig().(*Config)

	assert.Equal(t, 4, cfg.Agent.MaxConcurrency)
	assert.Equal(t, 25*time.Second, cfg.Agent.SweepTimeout)
}

// The guest is not done at the deadline, so it reports up 0 (or up 1 when its result arrived in time); a
// read cut by the deadline is no reason for a warning.
func TestAgent_ADeadlineThatCutsAReadAfterAGoodPingWarnsNothing(t *testing.T) {
	f := manyGuestsFake(t, 1, 0)
	f.mu.Lock()
	f.delay, f.delayOnly = 10*time.Second, "/get-osinfo"
	f.mu.Unlock()
	h := newAgent(t, f, func(c *Config) { c.Agent.Timeout, c.Agent.SweepTimeout = 5*time.Second, 300*time.Millisecond })

	md, err := h.s.sweep(context.Background(), time.Now())

	require.NoError(t, err)
	assert.Len(t, agentMetrics(md)["pve.guest.agent.up"].forVMID(1), 1)
	assert.Empty(t, agentMetrics(md)["pve.guest.agent.os.info"].forVMID(1))
	assert.Empty(t, h.logs.FilterLevelExact(zapcore.WarnLevel).All(), "a cut read is not an unreadable answer")
	assert.False(t, h.s.readWarned[1], "and it does not mute a later real warning")
}

func sweepAgentAt(t *testing.T, h *agentHarness, at time.Time) map[string]*agentMetric {
	t.Helper()
	md, err := h.s.sweep(context.Background(), at)
	require.NoError(t, err)
	return agentMetrics(md)
}

func killAgent(f *fakePVE, vmid int) {
	f.set(fmt.Sprintf("%s/%d/agent/ping", agentPrefix, vmid), http.StatusInternalServerError, "QEMU guest agent is not running")
}

func TestAgent_WhileUpIsZeroTheLastOSAndAddressesAreReEmittedWithAGrowingAge(t *testing.T) {
	f := agentFake(t)
	h := newAgent(t, f, nil)
	t0 := time.Now()
	first := sweepAgentAt(t, h, t0)
	killAgent(f, 100)

	second := sweepAgentAt(t, h, t0.Add(90*time.Second))
	third := sweepAgentAt(t, h, t0.Add(180*time.Second))

	assert.Equal(t, first["pve.guest.agent.os.info"].forVMID(100), second["pve.guest.agent.os.info"].forVMID(100), "the last OS is kept")
	assert.Equal(t, first["pve.guest.agent.ip.info"].forVMID(100), second["pve.guest.agent.ip.info"].forVMID(100), "and the last addresses")
	assert.Equal(t, 0.0, second["pve.guest.agent.up"].forVMID(100)[0].value)
	assert.Empty(t, second["pve.guest.agent.ping.duration"].forVMID(100))
	require.Len(t, second["pve.guest.agent.read.age"].forVMID(100), 1)
	assert.Equal(t, 90.0, second["pve.guest.agent.read.age"].forVMID(100)[0].value)
	assert.Equal(t, 180.0, third["pve.guest.agent.read.age"].forVMID(100)[0].value, "the age grows")
}

func TestAgent_TheRetainedSeriesEndAfterRetainLastFor(t *testing.T) {
	f := agentFake(t)
	h := newAgent(t, f, func(c *Config) { c.Agent.RetainLastFor = time.Hour })
	t0 := time.Now()
	sweepAgentAt(t, h, t0)
	killAgent(f, 100)

	inside := sweepAgentAt(t, h, t0.Add(59*time.Minute))
	past := sweepAgentAt(t, h, t0.Add(61*time.Minute))
	later := sweepAgentAt(t, h, t0.Add(62*time.Minute))

	assert.NotEmpty(t, inside["pve.guest.agent.os.info"].forVMID(100))
	for _, m := range []map[string]*agentMetric{past, later} {
		assert.Equal(t, 0.0, m["pve.guest.agent.up"].forVMID(100)[0].value, "up stays 0")
		assert.Empty(t, m["pve.guest.agent.os.info"].forVMID(100))
		assert.Empty(t, m["pve.guest.agent.ip.info"].forVMID(100))
		assert.Empty(t, m["pve.guest.agent.read.age"].forVMID(100))
	}
}

func TestAgent_AStoppedOrDeletedGuestEmitsNothingAndLosesItsCache(t *testing.T) {
	f := agentFake(t)
	h := newAgent(t, f, nil)
	t0 := time.Now()
	sweepAgentAt(t, h, t0)

	f.ok(agentPrefix, `{"data":[{"vmid":100,"name":"web","status":"stopped"}]}`)
	stopped := sweepAgentAt(t, h, t0.Add(time.Minute))
	f.ok(agentPrefix, `{"data":[]}`)
	deleted := sweepAgentAt(t, h, t0.Add(2*time.Minute))
	f.ok(agentPrefix, `{"data":[{"vmid":100,"name":"web","status":"running"}]}`)
	killAgent(f, 100)
	back := sweepAgentAt(t, h, t0.Add(3*time.Minute))

	for _, m := range []map[string]*agentMetric{stopped, deleted} {
		for name, am := range m {
			assert.Empty(t, am.forVMID(100), name)
		}
	}
	assert.Empty(t, back["pve.guest.agent.os.info"].forVMID(100), "the cache was dropped when the guest stopped")
}

func TestAgent_ARestartWithADeadAgentHasNoOSOrAddresses(t *testing.T) {
	f := agentFake(t)
	killAgent(f, 100)
	h := newAgent(t, f, nil)

	m := sweepAgentAt(t, h, time.Now())

	assert.Equal(t, 0.0, m["pve.guest.agent.up"].forVMID(100)[0].value)
	assert.Empty(t, m["pve.guest.agent.os.info"].forVMID(100))
	assert.Empty(t, m["pve.guest.agent.read.age"].forVMID(100))
}

func TestAgent_AGuestCutAtTheDeadlineKeepsItsRetainedSeries(t *testing.T) {
	f := manyGuestsFake(t, 1, 0)
	h := newAgent(t, f, func(c *Config) { c.Agent.Timeout, c.Agent.SweepTimeout = 5*time.Second, 300*time.Millisecond })
	t0 := time.Now()
	sweepAgentAt(t, h, t0)
	f.mu.Lock()
	f.delay, f.delayOnly = 10*time.Second, "/agent/ping"
	f.mu.Unlock()

	m := sweepAgentAt(t, h, t0.Add(time.Minute))

	assert.Equal(t, 0.0, m["pve.guest.agent.up"].forVMID(1)[0].value)
	assert.NotEmpty(t, m["pve.guest.agent.os.info"].forVMID(1), "a hung guest shows its last known OS")
	assert.Equal(t, 60.0, m["pve.guest.agent.read.age"].forVMID(1)[0].value)
}

func TestAgent_RetainLastForDefaultsToADay(t *testing.T) {
	assert.Equal(t, 24*time.Hour, createDefaultConfig().(*Config).Agent.RetainLastFor)
}

func TestAgent_OSNameIsThePrettyNameElseTheName(t *testing.T) {
	for _, tc := range []struct {
		desc, osinfo, want string
	}{
		{"pretty name", `{"name":"Ubuntu","pretty-name":"Ubuntu 24.04.3 LTS","id":"ubuntu"}`, "Ubuntu 24.04.3 LTS"},
		{"no pretty name", `{"name":"Alpine Linux","id":"alpine"}`, "Alpine Linux"},
		{"neither", `{"id":"alpine"}`, ""},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			f := newFakePVE(t, false)
			f.ok(agentPrefix, `{"data":[{"vmid":100,"name":"web","status":"running"}]}`)
			f.ok(agentPrefix+"/100/agent/ping", `{"data":{}}`)
			f.ok(agentPrefix+"/100/agent/get-osinfo", agentResult(tc.osinfo))
			f.ok(agentPrefix+"/100/agent/network-get-interfaces", agentResult(`[]`))

			osInfo := sweepAgent(t, newAgent(t, f, nil))["pve.guest.agent.os.info"].forVMID(100)

			require.Len(t, osInfo, 1)
			got, present := osInfo[0].attrs["os.name"]
			assert.Equal(t, tc.want != "", present)
			assert.Equal(t, tc.want, got)
		})
	}
}
