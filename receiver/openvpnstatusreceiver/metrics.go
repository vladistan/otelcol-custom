// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package openvpnstatusreceiver

import (
	"time"

	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/pmetric"
)

const (
	bytesReceivedMetric  = "openvpn.client.bytes_received"
	bytesSentMetric      = "openvpn.client.bytes_sent"
	connectedSinceMetric = "openvpn.client.connected_since"

	serverUpMetric        = "openvpn.server.up"
	serverClientsMetric   = "openvpn.server.clients"
	serverStatusAgeMetric = "openvpn.server.status_age"
)

// serverState is what one poll says about the server itself. It is sent with
// every poll, so a server with no client still reports.
type serverState struct {
	up bool
	// clients is the number of sessions in the file; it is set with hasContent.
	clients int
	// age is the age of the Updated line; it is set with hasContent.
	age        time.Duration
	hasContent bool
}

// serverStateOf reads the state of the server from a parsed snapshot at now.
// A future Updated line counts as age 0.
func (r *statusReceiver) serverStateOf(snap snapshot, now time.Time) serverState {
	age := max(now.Sub(snap.at), 0)
	return serverState{
		up:         age <= r.config.StaleAfter,
		clients:    len(snap.clients),
		age:        age,
		hasContent: true,
	}
}

// addServerMetrics writes the three server gauges. With no readable content
// only openvpn.server.up is written.
func addServerMetrics(sm pmetric.ScopeMetrics, state serverState, now time.Time) {
	at := pcommon.NewTimestampFromTime(now)
	up := int64(0)
	if state.up {
		up = 1
	}
	putGauge(sm, serverUpMetric, "1", "1 when the status file is readable and its Updated line is not older than stale_after, else 0", up, at)
	if !state.hasContent {
		return
	}
	putGauge(sm, serverClientsMetric, "{client}", "Client sessions in the status file; 0 when no client is connected", int64(state.clients), at)
	putGauge(sm, serverStatusAgeMetric, "s", "Age of the Updated line of the status file", int64(state.age/time.Second), at)
}

func putGauge(sm pmetric.ScopeMetrics, name, unit, description string, value int64, at pcommon.Timestamp) {
	m := sm.Metrics().AppendEmpty()
	m.SetName(name)
	m.SetDescription(description)
	m.SetUnit(unit)
	dp := m.SetEmptyGauge().DataPoints().AppendEmpty()
	dp.SetIntValue(value)
	dp.SetTimestamp(at)
}

// clientTotals is what the metrics key on: a client name and its IP. Sessions of
// one name from one IP (clients behind one NAT) share it, so their bytes are
// summed and the earliest start is kept. The sum falls when one of them ends,
// with no reset marker.
type clientTotals struct {
	commonName string
	ip         string
	received   int64
	sent       int64
	start      time.Time
}

func mergeClients(clients []client) []*clientTotals {
	var out []*clientTotals
	index := map[[2]string]*clientTotals{}
	for _, c := range clients {
		key := [2]string{c.commonName, c.ip}
		s, ok := index[key]
		if !ok {
			s = &clientTotals{commonName: c.commonName, ip: c.ip}
			index[key] = s
			out = append(out, s)
		}
		s.received += c.bytesReceived
		s.sent += c.bytesSent
		if !c.connectedAt.IsZero() && (s.start.IsZero() || c.connectedAt.Before(s.start)) {
			s.start = c.connectedAt
		}
	}
	return out
}

// buildMetrics returns one batch: the server gauges, and the client series when
// clients is set.
func (r *statusReceiver) buildMetrics(snap snapshot, clients bool, state serverState, now time.Time) pmetric.Metrics {
	md := pmetric.NewMetrics()
	sm := md.ResourceMetrics().AppendEmpty().ScopeMetrics().AppendEmpty()
	sm.Scope().SetName(scopeName)
	addServerMetrics(sm, state, now)
	if clients {
		r.addClientMetrics(sm, snap)
	}
	return md
}

// addClientMetrics writes the two byte counters as cumulative sums that start
// when the session started, so a reconnect reads as a counter reset, and the
// session start as a gauge of Unix seconds. A series without a readable start
// has no start time and no gauge point.
func (r *statusReceiver) addClientMetrics(sm pmetric.ScopeMetrics, snap snapshot) {
	received := byteSum(sm, bytesReceivedMetric, "Bytes received from the client in the session")
	sent := byteSum(sm, bytesSentMetric, "Bytes sent to the client in the session")
	since := sm.Metrics().AppendEmpty()
	since.SetName(connectedSinceMetric)
	since.SetDescription("Start of the client session as a Unix timestamp in seconds; an absolute time, not a duration")
	since.SetUnit("s")
	sinceGauge := since.SetEmptyGauge().DataPoints()

	at := pcommon.NewTimestampFromTime(snap.at)
	for _, totals := range mergeClients(snap.clients) {
		for _, target := range []struct {
			dps   pmetric.NumberDataPointSlice
			value int64
		}{{received, totals.received}, {sent, totals.sent}} {
			dp := target.dps.AppendEmpty()
			setClient(dp, totals)
			dp.SetIntValue(target.value)
			dp.SetTimestamp(at)
			if !totals.start.IsZero() {
				dp.SetStartTimestamp(pcommon.NewTimestampFromTime(totals.start))
			}
		}
		if !totals.start.IsZero() {
			dp := sinceGauge.AppendEmpty()
			setClient(dp, totals)
			dp.SetIntValue(totals.start.Unix())
			dp.SetTimestamp(at)
		}
	}
}

func byteSum(sm pmetric.ScopeMetrics, name, description string) pmetric.NumberDataPointSlice {
	m := sm.Metrics().AppendEmpty()
	m.SetName(name)
	m.SetDescription(description)
	m.SetUnit("By")
	sum := m.SetEmptySum()
	sum.SetIsMonotonic(true)
	sum.SetAggregationTemporality(pmetric.AggregationTemporalityCumulative)
	return sum.DataPoints()
}

func setClient(dp pmetric.NumberDataPoint, totals *clientTotals) {
	dp.Attributes().PutStr("user.name", totals.commonName)
	dp.Attributes().PutStr("client.address", totals.ip)
	if totals.commonName == undefName {
		dp.Attributes().PutBool("unauthenticated", true)
	}
}

// undefName is the common name OpenVPN shows for a client that has not been authenticated.
const undefName = "UNDEF"
