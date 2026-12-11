// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package ipsecreceiver

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/receiver/receivertest"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

func newTestReceiver(t *testing.T, cfg *Config, run runFunc) (*ipsecReceiver, *observer.ObservedLogs) {
	t.Helper()
	core, logs := observer.New(zapcore.DebugLevel)
	settings := receivertest.NewNopSettings(NewFactory().Type())
	settings.Logger = zap.New(core)
	r := newReceiver(settings, cfg, consumertest.NewNop())
	if run != nil {
		r.run = run
	}
	r.started = time.Unix(1000, 0)
	return r, logs
}

func cfgFor(socket string, fallback bool) *Config {
	return &Config{CollectionInterval: time.Second, ViciSocket: socket, Fallback: fallback, IpsecCommand: "ipsec", Timeout: time.Second}
}

// missingSocket returns a short path that does not exist; a long temp path
// would fail with another error on macOS.
func missingSocket(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "vici")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return filepath.Join(dir, "none")
}

func statusallRun(t *testing.T, calls *int) runFunc {
	text := fixtureText(t)
	return func(context.Context, string, time.Duration) ([]byte, error) {
		*calls++
		return []byte(text), nil
	}
}

func TestViciPathEmitsPerConnectionAndChildMetrics(t *testing.T) {
	r, _ := newTestReceiver(t, cfgFor(fakeVici(t, [][]byte{eventAlpha()}, nil), true), nil)
	md := r.scrape(context.Background(), time.Unix(2000, 0))

	assert.Empty(t, points(t, md, "ipsec.source.up"), "the source series is gone")
	ike := points(t, md, "ipsec.ike_sa.state")
	require.Len(t, ike, 1)
	assert.EqualValues(t, 1, ike[0].IntValue())
	assert.Equal(t, "established", attr(ike[0], "ipsec.state"))
	assert.Equal(t, "alpha", attr(ike[0], "ipsec.connection"))
	assert.EqualValues(t, 7200, points(t, md, "ipsec.ike_sa.age")[0].IntValue())
	assert.EqualValues(t, 1800, points(t, md, "ipsec.ike_sa.rekey_in")[0].IntValue())
	assert.EqualValues(t, 18000, points(t, md, "ipsec.ike_sa.reauth_in")[0].IntValue())

	children := points(t, md, "ipsec.child_sa.state")
	require.Len(t, children, 2)
	assert.Equal(t, "installed", attr(children[0], "ipsec.state"))
	io := points(t, md, "ipsec.child_sa.io")
	require.Len(t, io, 4)
	assert.Equal(t, "receive", attr(io[0], "network.io.direction"))
	assert.EqualValues(t, 1000, io[0].IntValue())
	assert.Equal(t, time.Unix(2000-120, 0).UnixNano(), int64(io[0].StartTimestamp()))
	assert.Len(t, points(t, md, "ipsec.child_sa.packets"), 4)
	assert.Len(t, points(t, md, "ipsec.child_sa.last_use"), 4)
}

func TestInstalledChildCountShowsDuplicates(t *testing.T) {
	var calls int
	r, _ := newTestReceiver(t, cfgFor(missingSocket(t), true), statusallRun(t, &calls))
	md := r.scrape(context.Background(), time.Unix(2000, 0))

	counts := map[string]int64{}
	for _, dp := range points(t, md, "ipsec.connection.child_sas.installed") {
		counts[attr(dp, "ipsec.connection")] = dp.IntValue()
	}
	assert.Equal(t, map[string]int64{"alpha": 5, "beta": 0, "gamma": 1}, counts)
	alphaStates := map[string]string{}
	reqids := map[string]bool{}
	for _, dp := range points(t, md, "ipsec.child_sa.state") {
		if attr(dp, "ipsec.connection") == "alpha" {
			alphaStates[attr(dp, "ipsec.child_sa.id")] = attr(dp, "ipsec.state")
			reqids[attr(dp, "ipsec.child_sa.reqid")] = true
		}
	}
	assert.Len(t, alphaStates, 5, "five installed children; the replaced one has no series")
	assert.Equal(t, map[string]bool{"1": true}, reqids, "one reqid for all five")
	for id, st := range alphaStates {
		assert.Equal(t, "installed", st, id)
	}
}

// The installed child count and the IKE event counters, read over vici. The second server answers
// with the same connection under a new IKE SA id and with one child no longer installed.
func TestViciPathCountsInstalledChildrenAndIKEEvents(t *testing.T) {
	r, _ := newTestReceiver(t, cfgFor(fakeVici(t, [][]byte{eventAlpha()}, nil), false), nil)
	installed := func(md pmetric.Metrics) int64 {
		dps := points(t, md, "ipsec.connection.child_sas.installed")
		require.Len(t, dps, 1)
		assert.Equal(t, "alpha", attr(dps[0], "ipsec.connection"))
		return dps[0].IntValue()
	}
	events := func(md pmetric.Metrics) map[string]int64 {
		out := map[string]int64{}
		for _, dp := range points(t, md, "ipsec.ike_sa.events") {
			out[attr(dp, "ipsec.connection")+"/"+attr(dp, "ipsec.event")] = dp.IntValue()
		}
		return out
	}

	first := r.scrape(context.Background(), time.Unix(2000, 0))
	assert.EqualValues(t, 2, installed(first))
	assert.Equal(t, map[string]int64{"alpha/established": 0, "alpha/deleted": 0}, events(first), "the first read is the baseline")

	next := bytes.Replace(eventAlpha(), encKV("uniqueid", "3"), encKV("uniqueid", "9"), 1)
	next = bytes.Replace(next, encKV("state", "INSTALLED"), encKV("state", "ROUTED"), 1)
	r.config.ViciSocket = fakeVici(t, [][]byte{next}, nil)
	second := r.scrape(context.Background(), time.Unix(2060, 0))
	assert.EqualValues(t, 1, installed(second), "a routed child is not installed")
	assert.Equal(t, map[string]int64{"alpha/established": 1, "alpha/deleted": 1}, events(second))
}

func TestFallbackRunsOnlyWhenSocketIsUnavailableAndEnabled(t *testing.T) {
	good := fakeVici(t, [][]byte{eventAlpha()}, nil)
	tests := []struct {
		name      string
		socket    string
		fallback  bool
		wantCalls int
		wantEmpty bool
	}{
		{"socket answers", good, true, 0, false},
		{"socket missing, fallback on", missingSocket(t), true, 1, false},
		{"socket missing, fallback off", missingSocket(t), false, 0, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var calls int
			r, _ := newTestReceiver(t, cfgFor(tt.socket, tt.fallback), statusallRun(t, &calls))
			md := r.scrape(context.Background(), time.Unix(2000, 0))
			assert.Equal(t, tt.wantCalls, calls)
			assert.Equal(t, tt.wantEmpty, md.DataPointCount() == 0)
		})
	}
}

func TestMissingSocketWarnsOncePerOutageWithFallbackOn(t *testing.T) {
	var calls int
	r, logs := newTestReceiver(t, cfgFor(missingSocket(t), true), statusallRun(t, &calls))
	for range 3 {
		md := r.scrape(context.Background(), time.Unix(2000, 0))
		assert.NotZero(t, md.DataPointCount(), "the fallback answers")
	}
	warns := logs.FilterLevelExact(zapcore.WarnLevel)
	require.Equal(t, 1, warns.Len(), "one WARN for the outage, not one per poll")
	assert.Equal(t, "socket_missing", warns.All()[0].ContextMap()["reason"])

	r.config.ViciSocket = fakeVici(t, [][]byte{eventAlpha()}, nil)
	r.scrape(context.Background(), time.Unix(2001, 0))
	assert.Equal(t, 1, logs.FilterLevelExact(zapcore.WarnLevel).Len(), "a working socket logs nothing")
	r.config.ViciSocket = missingSocket(t)
	r.scrape(context.Background(), time.Unix(2002, 0))
	assert.Equal(t, 2, logs.FilterLevelExact(zapcore.WarnLevel).Len(), "a new outage warns again")
}

func TestMissingSocketWarnsOnceWithFallbackOff(t *testing.T) {
	var calls int
	r, logs := newTestReceiver(t, cfgFor(missingSocket(t), false), statusallRun(t, &calls))
	for range 3 {
		md := r.scrape(context.Background(), time.Unix(2000, 0))
		assert.Zero(t, md.DataPointCount())
	}
	assert.Zero(t, calls)
	warns := logs.FilterLevelExact(zapcore.WarnLevel)
	require.Equal(t, 1, warns.Len())
	assert.Equal(t, "socket_missing", warns.All()[0].ContextMap()["reason"])
}

func TestProtocolErrorOnAnOpenSocketDoesNotFallBack(t *testing.T) {
	path := fakeVici(t, nil, func(c net.Conn) {
		_, _, _, _ = readPacket(c)
		_, _ = c.Write(frame(pktEvtUnknown, "", nil))
	})
	var calls int
	r, logs := newTestReceiver(t, cfgFor(path, true), statusallRun(t, &calls))
	md := r.scrape(context.Background(), time.Unix(2000, 0))
	assert.Zero(t, calls)
	assert.Zero(t, md.DataPointCount())
	assert.Equal(t, "protocol", logs.FilterMessage("IPsec source unavailable").All()[0].ContextMap()["reason"])
}

func TestUnreachableSourcesEmitNothing(t *testing.T) {
	missingCmd := func(context.Context, string, time.Duration) ([]byte, error) {
		return nil, &sourceError{kind: "command_missing"}
	}
	r, logs := newTestReceiver(t, cfgFor(missingSocket(t), true), missingCmd)
	for range 3 {
		md := r.scrape(context.Background(), time.Unix(2000, 0))
		assert.Zero(t, md.MetricCount())
	}
	unavail := logs.FilterMessage("IPsec source unavailable")
	require.Equal(t, 1, unavail.Len(), "one warning per change of reason")
	assert.Equal(t, "command_missing", unavail.All()[0].ContextMap()["reason"])
}

func TestGarbageCommandOutputIsReportedWithoutItsText(t *testing.T) {
	garbage := func(context.Context, string, time.Duration) ([]byte, error) {
		return []byte("secret: TOKENVALUE6\n"), nil // pragma: allowlist secret
	}
	r, logs := newTestReceiver(t, cfgFor(missingSocket(t), true), garbage)
	md := r.scrape(context.Background(), time.Unix(2000, 0))
	assert.Zero(t, md.MetricCount())
	assert.NotContains(t, dump(md)+dumpLogs(logs), "TOKENVALUE6")
}

func TestCountersNeverDecreaseWhileAnSAStays(t *testing.T) {
	text := fixtureText(t)
	run := func(context.Context, string, time.Duration) ([]byte, error) {
		// Each poll adds traffic to the recorded counters.
		text = strings.Replace(text, "1000 bytes_i", "1500 bytes_i", 1)
		return []byte(text), nil
	}
	r, _ := newTestReceiver(t, cfgFor(missingSocket(t), true), run)
	var prev map[string]int64
	for i := 0; i < 3; i++ {
		md := r.scrape(context.Background(), time.Unix(2000+int64(i), 0))
		cur := map[string]int64{}
		for _, dp := range points(t, md, "ipsec.child_sa.io") {
			cur[attr(dp, "ipsec.child_sa.id")+attr(dp, "network.io.direction")] = dp.IntValue()
		}
		for k, v := range prev {
			assert.GreaterOrEqual(t, cur[k], v, k)
		}
		prev = cur
	}
}

func TestIKEEventsCountAppearancesAndDisappearances(t *testing.T) {
	text := fixtureText(t)
	cur := text
	run := func(context.Context, string, time.Duration) ([]byte, error) { return []byte(cur), nil }
	r, _ := newTestReceiver(t, cfgFor(missingSocket(t), true), run)

	events := func(md pmetric.Metrics) map[string]int64 {
		out := map[string]int64{}
		for _, dp := range points(t, md, "ipsec.ike_sa.events") {
			out[attr(dp, "ipsec.connection")+"/"+attr(dp, "ipsec.event")] = dp.IntValue()
		}
		return out
	}
	first := events(r.scrape(context.Background(), time.Unix(1, 0)))
	assert.EqualValues(t, 0, first["alpha/established"], "the first read is the baseline")

	cur = strings.ReplaceAll(text, "alpha[3]", "alpha[9]")
	second := events(r.scrape(context.Background(), time.Unix(2, 0)))
	assert.EqualValues(t, 1, second["alpha/established"])
	assert.EqualValues(t, 1, second["alpha/deleted"])
	assert.EqualValues(t, 0, second["gamma/deleted"])
}

func TestNoSAsEmitNothing(t *testing.T) {
	run := func(context.Context, string, time.Duration) ([]byte, error) {
		return []byte("Connections:\nSecurity Associations (0 up, 0 connecting):\n  none\n"), nil
	}
	r, logs := newTestReceiver(t, cfgFor(missingSocket(t), true), run)
	md := r.scrape(context.Background(), time.Unix(2000, 0))
	assert.Zero(t, md.MetricCount())
	assert.Zero(t, md.DataPointCount())
	for _, e := range logs.FilterLevelExact(zapcore.WarnLevel).All() {
		assert.NotEqual(t, "IPsec source unavailable", e.Message, "an empty read is not a failure")
	}
}

func TestHalfEstablishedSAHasStateAndNoTraffic(t *testing.T) {
	run := func(context.Context, string, time.Duration) ([]byte, error) {
		return []byte("Security Associations (0 up, 1 connecting):\n" +
			"       beta[4]: CONNECTING, 192.0.2.10[%any]...203.0.113.30[%any]\n"), nil // invented
	}
	r, _ := newTestReceiver(t, cfgFor(missingSocket(t), true), run)
	md := r.scrape(context.Background(), time.Unix(2000, 0))
	ike := points(t, md, "ipsec.ike_sa.state")
	require.Len(t, ike, 1)
	assert.Equal(t, "connecting", attr(ike[0], "ipsec.state"))
	assert.EqualValues(t, 1, ike[0].IntValue())
	for _, name := range []string{"ipsec.child_sa.state", "ipsec.child_sa.io", "ipsec.child_sa.packets", "ipsec.child_sa.last_use"} {
		assert.Empty(t, points(t, md, name), name)
	}
}

func TestStateMapping(t *testing.T) {
	for in, want := range map[string]string{"ESTABLISHED": "established", "REKEYING": "established", "CONNECTING": "connecting", "PASSIVE": "connecting"} {
		got, ok := ikeStateValue(in)
		assert.True(t, ok, in)
		assert.Equal(t, want, got, in)
	}
	for in, want := range map[string]string{"INSTALLED": "installed", "REKEYING": "installed", "ROUTED": "connecting", "INSTALLING": "connecting"} {
		got, ok := childStateValue(in)
		assert.True(t, ok, in)
		assert.Equal(t, want, got, in)
	}
	for _, in := range []string{"DELETING", "DESTROYING", "WHATEVER"} {
		_, ok := ikeStateValue(in)
		assert.False(t, ok, in)
	}
	for _, in := range []string{"REKEYED", "DELETING", "DELETED", "DESTROYING", "WHATEVER"} {
		_, ok := childStateValue(in)
		assert.False(t, ok, in)
	}
}

func ioByKey(t *testing.T, md pmetric.Metrics) map[string]pmetric.NumberDataPoint {
	t.Helper()
	out := map[string]pmetric.NumberDataPoint{}
	for _, dp := range points(t, md, "ipsec.child_sa.io") {
		out[attr(dp, "ipsec.child_sa.id")+"/"+attr(dp, "network.io.direction")] = dp
	}
	return out
}

func TestCounterDropRestartsTheSumAtPollTime(t *testing.T) {
	text := fixtureText(t)
	cur := text
	run := func(context.Context, string, time.Duration) ([]byte, error) { return []byte(cur), nil }
	r, _ := newTestReceiver(t, cfgFor(missingSocket(t), true), run)

	first := ioByKey(t, r.scrape(context.Background(), time.Unix(2000, 0)))
	startFirst := first["7/receive"].StartTimestamp()
	assert.Equal(t, time.Unix(1000, 0).UnixNano(), int64(startFirst), "no install time: the receiver start")

	cur = strings.Replace(text, "1000 bytes_i", "1800 bytes_i", 1)
	grown := ioByKey(t, r.scrape(context.Background(), time.Unix(2060, 0)))
	assert.EqualValues(t, 1800, grown["7/receive"].IntValue())
	assert.Equal(t, startFirst, grown["7/receive"].StartTimestamp(), "growth keeps the start")

	cur = strings.Replace(text, "1000 bytes_i", "40 bytes_i", 1)
	dropped := ioByKey(t, r.scrape(context.Background(), time.Unix(2120, 0)))
	assert.EqualValues(t, 40, dropped["7/receive"].IntValue(), "the new sum, never a negative delta")
	assert.Equal(t, time.Unix(2120, 0).UnixNano(), int64(dropped["7/receive"].StartTimestamp()))
	assert.Equal(t, startFirst, dropped["8/receive"].StartTimestamp(), "other series keep their start")

	cur = strings.Replace(text, "1000 bytes_i", "90 bytes_i", 1)
	after := ioByKey(t, r.scrape(context.Background(), time.Unix(2180, 0)))
	assert.Equal(t, time.Unix(2120, 0).UnixNano(), int64(after["7/receive"].StartTimestamp()), "the restart start stays")
}

func TestCounterStateIsPrunedWhenASeriesDisappears(t *testing.T) {
	text := fixtureText(t)
	cur := text
	run := func(context.Context, string, time.Duration) ([]byte, error) { return []byte(cur), nil }
	r, _ := newTestReceiver(t, cfgFor(missingSocket(t), true), run)
	r.scrape(context.Background(), time.Unix(2000, 0))
	before := len(r.counters.series)
	require.NotZero(t, before)

	cur = "Security Associations (1 up, 0 connecting):\n" +
		"       gamma[5]: ESTABLISHED 30 seconds ago, 192.0.2.10[192.0.2.10]...203.0.113.40[203.0.113.40]\n" +
		"       gamma{13}:  INSTALLED, TUNNEL, reqid 2, ESP SPIs: d0000011_i d0000012_o\n" +
		"       gamma{13}:  AES_GCM_16_256, 1500 bytes_i (3 pkts), 900 bytes_o (2 pkts, 1d ago), rekeying in 2 hours\n"
	r.scrape(context.Background(), time.Unix(2060, 0))
	assert.Equal(t, 4, len(r.counters.series), "gamma only: bytes and packets in both directions")
	assert.Less(t, len(r.counters.series), before)
}

func TestFailedReadDoesNotCountEvents(t *testing.T) {
	text := fixtureText(t)
	fail := false
	run := func(context.Context, string, time.Duration) ([]byte, error) {
		if fail {
			return nil, &sourceError{kind: "timeout"}
		}
		return []byte(text), nil
	}
	r, _ := newTestReceiver(t, cfgFor(missingSocket(t), true), run)
	r.scrape(context.Background(), time.Unix(1, 0))
	fail = true
	r.scrape(context.Background(), time.Unix(2, 0))
	fail = false
	md := r.scrape(context.Background(), time.Unix(3, 0))
	for _, dp := range points(t, md, "ipsec.ike_sa.events") {
		assert.EqualValues(t, 0, dp.IntValue())
	}
}

func dump(md pmetric.Metrics) string {
	var sb strings.Builder
	if md.ResourceMetrics().Len() == 0 {
		return ""
	}
	ms := md.ResourceMetrics().At(0).ScopeMetrics().At(0).Metrics()
	for i := 0; i < ms.Len(); i++ {
		sb.WriteString(ms.At(i).Name() + ms.At(i).Description() + "\n")
		var dps pmetric.NumberDataPointSlice
		if ms.At(i).Type() == pmetric.MetricTypeSum {
			dps = ms.At(i).Sum().DataPoints()
		} else {
			dps = ms.At(i).Gauge().DataPoints()
		}
		for j := 0; j < dps.Len(); j++ {
			sb.WriteString(fmt.Sprint(dps.At(j).IntValue()) + fmt.Sprint(dps.At(j).Attributes().AsRaw()) + "\n")
		}
	}
	return sb.String()
}

func dumpLogs(logs *observer.ObservedLogs) string {
	var sb strings.Builder
	for _, e := range logs.All() {
		sb.WriteString(e.Message + fmt.Sprint(e.ContextMap()))
	}
	return sb.String()
}

func TestNoSecretReachesMetricsOrLogs(t *testing.T) {
	var calls int
	for name, cfg := range map[string]*Config{
		"vici":      cfgFor(fakeVici(t, [][]byte{eventAlpha()}, nil), true),
		"statusall": cfgFor(missingSocket(t), true),
	} {
		r, logs := newTestReceiver(t, cfg, statusallRun(t, &calls))
		md := r.scrape(context.Background(), time.Unix(2000, 0))
		all := dump(md) + dumpLogs(logs)
		for _, token := range []string{"TOKENVALUE1", "TOKENVALUE2", "SECRETTOKENX1"} {
			assert.NotContains(t, all, token, name)
		}
	}
}

func TestStartScrapesAndShutdownStops(t *testing.T) {
	sink := new(consumertest.MetricsSink)
	settings := receivertest.NewNopSettings(NewFactory().Type())
	cfg := cfgFor(fakeVici(t, [][]byte{eventAlpha()}, nil), false)
	r := newReceiver(settings, cfg, sink)
	require.NoError(t, r.Start(context.Background(), componenttest.NewNopHost()))
	require.Eventually(t, func() bool { return len(sink.AllMetrics()) > 0 }, 3*time.Second, 20*time.Millisecond)
	require.NoError(t, r.Shutdown(context.Background()))
}

func TestFactoryAndConfig(t *testing.T) {
	f := NewFactory()
	assert.Equal(t, "ipsec", f.Type().String())
	cfg := f.CreateDefaultConfig().(*Config)
	require.NoError(t, componenttest.CheckConfigStruct(cfg))
	require.NoError(t, cfg.Validate())
	assert.True(t, cfg.Fallback, "fallback is on by default")
	assert.Equal(t, "/var/run/charon.vici", cfg.ViciSocket)

	for name, mutate := range map[string]func(*Config){
		"interval": func(c *Config) { c.CollectionInterval = 0 },
		"timeout":  func(c *Config) { c.Timeout = 0 },
		"socket":   func(c *Config) { c.ViciSocket = "" },
		"command":  func(c *Config) { c.IpsecCommand = "" },
	} {
		bad := *cfg
		mutate(&bad)
		assert.Error(t, bad.Validate(), name)
	}
	off := *cfg
	off.Fallback, off.IpsecCommand = false, ""
	assert.NoError(t, off.Validate(), "no command needed with fallback off")

	m, err := f.CreateMetrics(context.Background(), receivertest.NewNopSettings(f.Type()), cfg, consumertest.NewNop())
	require.NoError(t, err)
	assert.NotNil(t, m)
}
