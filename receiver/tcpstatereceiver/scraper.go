// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package tcpstatereceiver

import (
	"context"
	"errors"
	"time"

	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.uber.org/zap"
)

const scopeName = "github.com/vladistan/otelcol-custom/receiver/tcpstatereceiver"

// stateNames are the states that always have a point, in the order of the Linux kernel. A socket
// in any other state is counted as stateUnknown, which has a point only while a socket is in it.
var stateNames = []string{
	"established", "syn_sent", "syn_recv", "fin_wait1", "fin_wait2", "time_wait",
	"close", "close_wait", "last_ack", "listen", "closing",
}

const stateUnknown = "unknown"

var errTableCut = errors.New("table cut at the read cap")

// socket is one TCP socket: its state name and its local port, in any address family.
type socket struct {
	state string
	port  uint16
}

// truncationReporter is implemented by a source that can stop reading a table at a size cap.
type truncationReporter interface {
	tableTruncated() bool
}

// source reads the TCP table and the ephemeral port range of the host.
type source interface {
	sockets() ([]socket, error)
	portRange() (first, last int, err error)
}

// scraper turns the TCP table into metrics; it is used from one goroutine only.
type scraper struct {
	logger      *zap.Logger
	src         source
	socketsWarn bool // a warning for a failed table read is open
	cutWarn     bool // a warning for a table cut at its read cap is open
	portsWarn   bool // a warning for a failed range read is open
}

func newScraper(logger *zap.Logger, src source) *scraper {
	return &scraper{logger: logger, src: src}
}

// scrape gives the connection counts when the table was read and the range metrics when the range
// was read; the ports in use need both. It gives no resource when neither was read. A failed read
// logs one warning until the read works again.
func (s *scraper) scrape(ctx context.Context) (pmetric.Metrics, error) {
	if err := ctx.Err(); err != nil {
		return pmetric.NewMetrics(), err
	}
	socks, sockErr := s.src.sockets()
	first, last, rangeErr := s.src.portRange()
	s.noteFailure(&s.socketsWarn, sockErr, "Cannot read the TCP socket table, so there are no connection counts")
	s.noteTruncation(sockErr)
	s.noteFailure(&s.portsWarn, rangeErr, "Cannot read the ephemeral port range, so there are no port metrics")
	if sockErr != nil && rangeErr != nil {
		return pmetric.NewMetrics(), nil
	}

	md := pmetric.NewMetrics()
	sm := md.ResourceMetrics().AppendEmpty().ScopeMetrics().AppendEmpty()
	sm.Scope().SetName(scopeName)
	now := pcommon.NewTimestampFromTime(time.Now())
	if sockErr == nil {
		addConnections(sm, now, socks)
	}
	if rangeErr == nil {
		size := int64(last - first + 1)
		addGauge(sm, now, "system.network.tcp.ephemeral.range", "{port}",
			"Size of the ephemeral port range.", size)
		if sockErr == nil {
			inUse := portsInUse(socks, first, last)
			addGauge(sm, now, "system.network.tcp.ephemeral.in_use", "{port}",
				"Ports of the range that are the local port of a TCP socket in any state.", inUse)
			addGauge(sm, now, "system.network.tcp.ephemeral.available", "{port}",
				"Ports of the range that no TCP socket uses.", size-inUse)
		}
	}
	return md, nil
}

// noteTruncation logs one warning while the source reads a table only up to its cap.
func (s *scraper) noteTruncation(sockErr error) {
	var err error
	if r, ok := s.src.(truncationReporter); ok && sockErr == nil && r.tableTruncated() {
		err = errTableCut
	}
	s.noteFailure(&s.cutWarn, err, "The TCP socket table is larger than the read cap, so the counts cover only its first part")
}

// noteFailure logs err once when a run of failures starts and clears the flag when a read works.
func (s *scraper) noteFailure(open *bool, err error, msg string) {
	if err == nil {
		*open = false
		return
	}
	if !*open {
		*open = true
		s.logger.Warn(msg, zap.Error(err))
	}
}

// portsInUse counts each port of [first, last] once, however many sockets use it.
func portsInUse(socks []socket, first, last int) int64 {
	seen := make(map[uint16]struct{})
	for _, sk := range socks {
		if int(sk.port) >= first && int(sk.port) <= last {
			seen[sk.port] = struct{}{}
		}
	}
	return int64(len(seen))
}

func addConnections(sm pmetric.ScopeMetrics, now pcommon.Timestamp, socks []socket) {
	counts := make(map[string]int64, len(stateNames)+1)
	for _, sk := range socks {
		counts[sk.state]++
	}
	m := sm.Metrics().AppendEmpty()
	m.SetName("system.network.tcp.connections")
	m.SetUnit("{connection}")
	m.SetDescription("TCP sockets by state.")
	dps := m.SetEmptyGauge().DataPoints()
	names := stateNames
	if counts[stateUnknown] > 0 {
		names = append(append([]string{}, stateNames...), stateUnknown)
	}
	for _, name := range names {
		dp := dps.AppendEmpty()
		dp.SetTimestamp(now)
		dp.Attributes().PutStr("state", name)
		dp.SetIntValue(counts[name])
	}
}

func addGauge(sm pmetric.ScopeMetrics, now pcommon.Timestamp, name, unit, description string, value int64) {
	m := sm.Metrics().AppendEmpty()
	m.SetName(name)
	m.SetUnit(unit)
	m.SetDescription(description)
	dp := m.SetEmptyGauge().DataPoints().AppendEmpty()
	dp.SetTimestamp(now)
	dp.SetIntValue(value)
}
