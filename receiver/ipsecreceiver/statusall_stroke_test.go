// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package ipsecreceiver

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/pdata/pmetric"
)

// All fixtures here are invented.

func hubText(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "statusall58_hub.txt"))
	require.NoError(t, err)
	return string(b)
}

// scrapeText reads text through the fallback taken for a missing vici socket.
func scrapeText(t *testing.T, text string) pmetric.Metrics {
	t.Helper()
	run := func(context.Context, string, time.Duration) ([]byte, error) { return []byte(text), nil }
	r, _ := newTestReceiver(t, cfgFor(missingSocket(t), true), run)
	return r.scrape(context.Background(), time.Unix(2000, 0))
}

// series maps the named attribute values, joined by "/", to the point value.
func series(t *testing.T, md pmetric.Metrics, name string, keys ...string) map[string]int64 {
	t.Helper()
	out := map[string]int64{}
	for _, dp := range points(t, md, name) {
		parts := make([]string, len(keys))
		for i, k := range keys {
			parts[i] = attr(dp, "ipsec."+k)
			if k == "dir" {
				parts[i] = attr(dp, "network.io.direction")
			}
		}
		key := strings.Join(parts, "/")
		require.NotContains(t, out, key, name)
		out[key] = dp.IntValue()
	}
	return out
}

func assertUniqueSeries(t *testing.T, md pmetric.Metrics) {
	t.Helper()
	seen := map[string]bool{}
	ms := md.ResourceMetrics().At(0).ScopeMetrics().At(0).Metrics()
	for i := range ms.Len() {
		name := ms.At(i).Name()
		for _, dp := range points(t, md, name) {
			key := name + fmt.Sprint(dp.Attributes().AsRaw())
			assert.False(t, seen[key], "duplicate series %s", key)
			seen[key] = true
		}
	}
}

func TestStrokeFiveChildrenOfOneReqidStaySeparate(t *testing.T) {
	md := scrapeText(t, hubText(t))
	assertUniqueSeries(t, md)

	assert.Equal(t, map[string]int64{"conn-a": 5, "conn-b": 1, "conn-c": 1},
		series(t, md, "ipsec.connection.child_sas.installed", "connection"))

	ofA := func(name string) map[string]int64 {
		out := series(t, md, name, "connection", "child_sa.id", "child_sa.reqid", "dir")
		for k := range out {
			if !strings.HasPrefix(k, "conn-a/") {
				delete(out, k)
			}
		}
		return out
	}
	want := func(in, out [5]int64) map[string]int64 {
		m := map[string]int64{}
		for i := range 5 {
			m[fmt.Sprintf("conn-a/%d/3/receive", 1850+i)] = in[i]
			m[fmt.Sprintf("conn-a/%d/3/transmit", 1850+i)] = out[i]
		}
		return m
	}
	io := ofA("ipsec.child_sa.io")
	assert.Equal(t, want([5]int64{842906, 1000, 30000, 500000, 7}, [5]int64{937369, 2000, 40000, 600000, 9}), io)
	assert.Equal(t, want([5]int64{2182, 11, 33, 555, 1}, [5]int64{2552, 22, 44, 666, 1}), ofA("ipsec.child_sa.packets"))
	assert.Equal(t, want([5]int64{0, 1, 3, 5, 7}, [5]int64{0, 2, 4, 6, 8}), ofA("ipsec.child_sa.last_use"))

	var in, out int64
	for k, v := range io {
		if strings.HasSuffix(k, "/receive") {
			in += v
		} else {
			out += v
		}
	}
	assert.EqualValues(t, 1373913, in)
	assert.EqualValues(t, 1579378, out)
}

func TestStrokeIKEStatesAndTimesWithIPv6Peers(t *testing.T) {
	md := scrapeText(t, hubText(t))

	assert.Equal(t, map[string]int64{"conn-a/159/established/2": 1, "conn-b/2/established/2": 1, "conn-c/7/established/2": 1},
		series(t, md, "ipsec.ike_sa.state", "connection", "ike_sa.id", "state", "ike_version"))
	assert.Equal(t, map[string]int64{"conn-a/159": 3 * 3600, "conn-b/2": 300, "conn-c/7": 1},
		series(t, md, "ipsec.ike_sa.age", "connection", "ike_sa.id"))
	assert.Equal(t, map[string]int64{"conn-b/2": 71 * 60},
		series(t, md, "ipsec.ike_sa.rekey_in", "connection", "ike_sa.id"))
	assert.Equal(t, map[string]int64{"conn-a/159": 4 * 3600, "conn-b/2": 2 * 3600},
		series(t, md, "ipsec.ike_sa.reauth_in", "connection", "ike_sa.id"))
	assert.NotContains(t, dump(md), "2001:db8", "no address is emitted")
}

// Both "ESP SPIs" and "ESP in UDP SPIs", with and without a PFS group.
func TestStrokeChildStatesTrafficAndRekeyTimes(t *testing.T) {
	md := scrapeText(t, hubText(t))

	assert.Equal(t, map[string]int64{
		"conn-a/conn-a/1850/3/installed": 1, "conn-a/conn-a/1851/3/installed": 1,
		"conn-a/conn-a/1852/3/installed": 1, "conn-a/conn-a/1853/3/installed": 1,
		"conn-a/conn-a/1854/3/installed": 1,
		"conn-b/conn-b/21/4/installed":   1, "conn-c/conn-c/31/5/installed": 1,
	}, series(t, md, "ipsec.child_sa.state", "connection", "child_sa.name", "child_sa.id", "child_sa.reqid", "state"))
	assert.Equal(t, map[string]int64{"1850": 117 * 60, "1851": 2 * 3600, "1852": 71 * 60, "1853": 45, "21": 3 * 86400},
		series(t, md, "ipsec.child_sa.rekey_in", "child_sa.id"), "disabled and active give no series")

	io := series(t, md, "ipsec.child_sa.io", "child_sa.id", "dir")
	assert.Len(t, io, 14)
	assert.EqualValues(t, 4096, io["21/receive"])
	assert.EqualValues(t, 8192, io["21/transmit"])
	assert.EqualValues(t, 0, io["31/receive"])
	assert.EqualValues(t, 128, io["31/transmit"])
	pkts := series(t, md, "ipsec.child_sa.packets", "child_sa.id", "dir")
	assert.EqualValues(t, 16, pkts["21/receive"])
	assert.EqualValues(t, 32, pkts["21/transmit"])
	assert.EqualValues(t, 1, pkts["31/transmit"])
	assert.NotContains(t, pkts, "31/receive", "no packet count without bytes")
}

func TestStrokeRoutedConnectionsEmitNothing(t *testing.T) {
	md := scrapeText(t, hubText(t))
	for _, id := range []string{"3", "4"} {
		for _, dp := range points(t, md, "ipsec.child_sa.state") {
			assert.NotEqual(t, id, attr(dp, "ipsec.child_sa.id"))
		}
	}

	head, _, found := strings.Cut(hubText(t), "Security Associations")
	require.True(t, found)
	require.Contains(t, head, "ROUTED")
	empty := scrapeText(t, head+"Security Associations (0 up, 0 connecting):\n  none\n")
	assert.Zero(t, empty.DataPointCount())
}

func TestStrokeMissingSocketRunsTheConfiguredCommand(t *testing.T) {
	var commands []string
	run := func(_ context.Context, command string, _ time.Duration) ([]byte, error) {
		commands = append(commands, command)
		return []byte(hubText(t)), nil
	}
	cfg := cfgFor(missingSocket(t), true)
	cfg.IpsecCommand = "invented-ipsec"
	g := gather(context.Background(), cfg, run)
	require.NoError(t, g.err)
	assert.Equal(t, sourceStatusall, g.source)
	assert.Equal(t, "socket_missing", g.viciDown)
	assert.Equal(t, []string{"invented-ipsec"}, commands)
	require.Len(t, g.sas, 3)
	assert.True(t, slices.ContainsFunc(g.sas, func(s ikeSA) bool { return s.conn == "conn-c" }))
}

// One IKE SA can carry child SAs configured under other names. Invented.
func TestStrokeChildWithItsOwnNameJoinsTheSessionAboveIt(t *testing.T) {
	md := scrapeText(t, `Security Associations (2 up, 0 connecting):
      conn-b[1]: ESTABLISHED 9 minutes ago, 192.0.2.1[192.0.2.1]...203.0.113.9[203.0.113.9]
      conn-a[2]: ESTABLISHED 8 minutes ago, 192.0.2.1[192.0.2.1]...198.51.100.2[198.51.100.2]
      conn-a{10}:  INSTALLED, TUNNEL, reqid 1, ESP SPIs: c0000a01_i c0000a02_o
      conn-a{10}:  AES_GCM_16_128, 100 bytes_i (1 pkt, 1s ago), 200 bytes_o (2 pkts, 1s ago), rekeying in 30 minutes
      conn-a-lan{11}:  INSTALLED, TUNNEL, reqid 2, ESP SPIs: c0000b01_i c0000b02_o
      conn-a-lan{11}:  AES_GCM_16_128, 300 bytes_i (3 pkts, 1s ago), 400 bytes_o (4 pkts, 1s ago), rekeying in 31 minutes
      conn-b{12}:  INSTALLED, TUNNEL, reqid 3, ESP SPIs: c0000c01_i c0000c02_o
      conn-b{12}:  AES_GCM_16_128, 500 bytes_i (5 pkts, 1s ago), 600 bytes_o (6 pkts, 1s ago), rekeying in 32 minutes
`)
	assert.Equal(t, map[string]int64{"conn-a/2/conn-a/10": 100, "conn-a/2/conn-a-lan/11": 300, "conn-a/2/conn-b/12": 500},
		receiveOnly(series(t, md, "ipsec.child_sa.io", "connection", "ike_sa.id", "child_sa.name", "child_sa.id", "dir")))
	assert.Equal(t, map[string]int64{"conn-a": 3, "conn-b": 0},
		series(t, md, "ipsec.connection.child_sas.installed", "connection"))
}

func receiveOnly(m map[string]int64) map[string]int64 {
	out := map[string]int64{}
	for k, v := range m {
		if key, ok := strings.CutSuffix(k, "/receive"); ok {
			out[key] = v
		}
	}
	return out
}

// A REKEYED or CREATED IKE SA is its own SA and leaves the one above intact. Invented.
func TestStrokeRekeyedAndCreatedIKESAs(t *testing.T) {
	md := scrapeText(t, `Security Associations (1 up, 1 connecting):
      conn-a[7]: ESTABLISHED 2 minutes ago, 192.0.2.1[192.0.2.1]...198.51.100.2[198.51.100.2]
      conn-a[7]: IKEv2 SPIs: aaaa0000bbbb1111_i* cccc2222dddd3333_r, pre-shared key reauthentication in 4 hours
      conn-a[6]: REKEYED, 192.0.2.1[192.0.2.1]...198.51.100.2[198.51.100.2]
      conn-a[6]: IKEv2 SPIs: eeee4444ffff5555_i* 0000666611117777_r
      conn-d[9]: CREATED, 192.0.2.1[%any]...203.0.113.9[%any]
`)
	assert.Equal(t, map[string]int64{"conn-a/7/established": 1, "conn-a/6/established": 1, "conn-d/9/connecting": 1},
		series(t, md, "ipsec.ike_sa.state", "connection", "ike_sa.id", "state"))
	assert.Equal(t, map[string]int64{"conn-a/7": 4 * 3600},
		series(t, md, "ipsec.ike_sa.reauth_in", "connection", "ike_sa.id"))
}
