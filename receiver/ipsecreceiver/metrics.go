// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package ipsecreceiver

import (
	"sort"
	"strings"
	"time"

	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/pmetric"
)

const scopeName = "github.com/vladistan/otelcol-custom/receiver/ipsecreceiver"

// eventCounts are the IKE SA establish and delete counts of one connection.
type eventCounts struct{ established, deleted int64 }

type builder struct {
	sm    pmetric.ScopeMetrics
	at    pcommon.Timestamp
	start pcommon.Timestamp
	tr    *counterTracker
}

func newBuilder(at, start time.Time) (*builder, pmetric.Metrics) {
	md := pmetric.NewMetrics()
	sm := md.ResourceMetrics().AppendEmpty().ScopeMetrics().AppendEmpty()
	sm.Scope().SetName(scopeName)
	return &builder{sm: sm, at: pcommon.NewTimestampFromTime(at), start: pcommon.NewTimestampFromTime(start)}, md
}

func (b *builder) gauge(name, unit, desc string) pmetric.NumberDataPointSlice {
	m := b.sm.Metrics().AppendEmpty()
	m.SetName(name)
	m.SetUnit(unit)
	m.SetDescription(desc)
	return m.SetEmptyGauge().DataPoints()
}

func (b *builder) counter(name, unit, desc string) pmetric.NumberDataPointSlice {
	m := b.sm.Metrics().AppendEmpty()
	m.SetName(name)
	m.SetUnit(unit)
	m.SetDescription(desc)
	s := m.SetEmptySum()
	s.SetIsMonotonic(true)
	s.SetAggregationTemporality(pmetric.AggregationTemporalityCumulative)
	return s.DataPoints()
}

func (b *builder) point(dps pmetric.NumberDataPointSlice, v int64, attrs map[string]string) pmetric.NumberDataPoint {
	dp := dps.AppendEmpty()
	dp.SetIntValue(v)
	dp.SetTimestamp(b.at)
	for k, s := range attrs {
		dp.Attributes().PutStr(k, s)
	}
	return dp
}

// ikeStateValue maps a strongSwan IKE SA state to an attribute value. A
// state that is going away has no value and no series.
func ikeStateValue(s string) (string, bool) {
	switch s {
	case "ESTABLISHED", "REKEYING", "REKEYED":
		return "established", true
	case "CONNECTING", "CREATED", "PASSIVE":
		return "connecting", true
	}
	return "", false
}

// childStateValue maps a strongSwan child SA state to an attribute value.
func childStateValue(s string) (string, bool) {
	switch s {
	case "INSTALLED", "UPDATING", "REKEYING":
		return "installed", true
	case "CREATED", "ROUTED", "INSTALLING", "RETRYING":
		return "connecting", true
	}
	return "", false
}

// buildMetrics turns one good read into metrics. It returns no metrics when
// there are no SAs.
func buildMetrics(sas []ikeSA, events map[string]*eventCounts, tr *counterTracker, at, start time.Time) pmetric.Metrics {
	if len(sas) == 0 {
		return pmetric.NewMetrics()
	}
	b, md := newBuilder(at, start)
	b.tr = tr
	ikeState := b.gauge("ipsec.ike_sa.state", "1", "1 for each IKE SA present; ipsec.state is established or connecting")
	ikeAge := b.gauge("ipsec.ike_sa.age", "s", "Seconds since the IKE SA was established")
	ikeRekey := b.gauge("ipsec.ike_sa.rekey_in", "s", "Seconds until the IKE SA rekeys")
	ikeReauth := b.gauge("ipsec.ike_sa.reauth_in", "s", "Seconds until the IKE SA reauthenticates")
	evts := b.counter("ipsec.ike_sa.events", "{event}", "IKE SAs seen established or gone since the receiver started")
	installed := b.gauge("ipsec.connection.child_sas.installed", "{sa}", "Child SAs in state INSTALLED per connection; more than one per reqid shows duplicates")
	childState := b.gauge("ipsec.child_sa.state", "1", "1 for each child SA present; ipsec.state is installed or connecting")
	io := b.counter("ipsec.child_sa.io", "By", "Bytes through the child SA")
	pkts := b.counter("ipsec.child_sa.packets", "{packet}", "Packets through the child SA")
	lastUse := b.gauge("ipsec.child_sa.last_use", "s", "Seconds since the last packet")
	childRekey := b.gauge("ipsec.child_sa.rekey_in", "s", "Seconds until the child SA rekeys")

	count := map[string]int64{}
	for _, ike := range sas {
		count[ike.conn] += 0
		ikeVal, ok := ikeStateValue(ike.state)
		if !ok {
			continue
		}
		base := map[string]string{"ipsec.connection": ike.conn, "ipsec.ike_sa.id": ike.id}
		ia := withAttrs(base, map[string]string{"ipsec.state": ikeVal})
		if ike.version != "" {
			ia["ipsec.ike_version"] = ike.version
		}
		b.point(ikeState, 1, ia)
		for _, g := range []struct {
			dps pmetric.NumberDataPointSlice
			v   int64
		}{{ikeAge, ike.age}, {ikeRekey, ike.rekeyIn}, {ikeReauth, ike.reauthIn}} {
			if g.v >= 0 {
				b.point(g.dps, g.v, base)
			}
		}
		for _, c := range ike.children {
			cstate, ok := childStateValue(c.state)
			if !ok {
				continue
			}
			ca := withAttrs(base, map[string]string{
				"ipsec.child_sa.name": c.name, "ipsec.child_sa.id": c.id, "ipsec.child_sa.reqid": c.reqid,
			})
			if c.state == "INSTALLED" {
				count[ike.conn]++
			}
			b.point(childState, 1, withAttrs(ca, map[string]string{"ipsec.state": cstate}))
			b.traffic("io", io, c, ca, c.bytesIn, c.bytesOut)
			b.traffic("packets", pkts, c, ca, c.packetsIn, c.packetsOut)
			b.dirGauge(lastUse, ca, c.useIn, c.useOut)
			if c.rekeyIn >= 0 {
				b.point(childRekey, c.rekeyIn, ca)
			}
		}
	}

	conns := make([]string, 0, len(count))
	for c := range count {
		conns = append(conns, c)
	}
	sort.Strings(conns)
	for _, c := range conns {
		b.point(installed, count[c], map[string]string{"ipsec.connection": c})
	}
	names := make([]string, 0, len(events))
	for c := range events {
		names = append(names, c)
	}
	sort.Strings(names)
	for _, c := range names {
		e := events[c]
		b.point(evts, e.established, map[string]string{"ipsec.connection": c, "ipsec.event": "established"}).SetStartTimestamp(b.start)
		b.point(evts, e.deleted, map[string]string{"ipsec.connection": c, "ipsec.event": "deleted"}).SetStartTimestamp(b.start)
	}
	tr.prune()
	b.sm.Metrics().RemoveIf(func(m pmetric.Metric) bool { return metricPoints(m) == 0 })
	return md
}

func metricPoints(m pmetric.Metric) int {
	if m.Type() == pmetric.MetricTypeSum {
		return m.Sum().DataPoints().Len()
	}
	return m.Gauge().DataPoints().Len()
}

func withAttrs(base, extra map[string]string) map[string]string {
	m := make(map[string]string, len(base)+len(extra))
	for k, v := range base {
		m[k] = v
	}
	for k, v := range extra {
		m[k] = v
	}
	return m
}

// traffic adds the receive and transmit points of a child SA counter. Its
// start is the install time when known, else the receiver start. A value that
// drops restarts the sum at the poll time.
func (b *builder) traffic(name string, dps pmetric.NumberDataPointSlice, c childSA, attrs map[string]string, in, out int64) {
	natural := b.start
	if c.installed >= 0 {
		natural = pcommon.Timestamp(uint64(b.at) - uint64(c.installed)*uint64(time.Second))
	}
	for _, d := range []struct {
		dir string
		v   int64
	}{{"receive", in}, {"transmit", out}} {
		if d.v < 0 {
			continue
		}
		key := strings.Join([]string{name, attrs["ipsec.connection"], attrs["ipsec.ike_sa.id"], attrs["ipsec.child_sa.id"], d.dir}, "|")
		start := b.tr.startFor(key, d.v, natural, b.at)
		m := withAttrs(attrs, map[string]string{"network.io.direction": d.dir})
		b.point(dps, d.v, m).SetStartTimestamp(start)
	}
}

func (b *builder) dirGauge(dps pmetric.NumberDataPointSlice, attrs map[string]string, in, out int64) {
	for _, d := range []struct {
		dir string
		v   int64
	}{{"receive", in}, {"transmit", out}} {
		if d.v < 0 {
			continue
		}
		m := map[string]string{"network.io.direction": d.dir}
		for k, v := range attrs {
			m[k] = v
		}
		b.point(dps, d.v, m)
	}
}
