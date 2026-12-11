// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package tightvncprocessor

import (
	"context"
	"strings"
	"time"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
)

const (
	byteOrderMark = "\xef\xbb\xbf"
	parseAttr     = "tightvnc.parse"
	parseFailed   = "failed"
)

type processorImpl struct {
	prefixes          []string
	closeTimePrefixes []string
	closeWindow       time.Duration
	closed            closedSources
	loc               *time.Location
	next              consumer.Logs
	tel               *telemetry
}

func (p *processorImpl) Start(context.Context, component.Host) error { return nil }

func (p *processorImpl) Shutdown(context.Context) error { return nil }

func (p *processorImpl) Capabilities() consumer.Capabilities {
	return consumer.Capabilities{MutatesData: true}
}

func (p *processorImpl) ConsumeLogs(ctx context.Context, ld plog.Logs) error {
	var t tally
	ld.ResourceLogs().RemoveIf(func(rl plog.ResourceLogs) bool {
		host := strAttr(rl.Resource().Attributes(), "host.name")
		rl.ScopeLogs().RemoveIf(func(sl plog.ScopeLogs) bool {
			sl.LogRecords().RemoveIf(func(lr plog.LogRecord) bool { return p.process(lr, host, &t) })
			return sl.LogRecords().Len() == 0
		})
		return rl.ScopeLogs().Len() == 0
	})
	p.tel.flush(ctx, t)
	if ld.LogRecordCount() == 0 {
		return nil
	}
	return p.next.ConsumeLogs(ctx, ld)
}

// process reports whether the record is noise to drop. A line it cannot parse is kept, tagged
// and counted: an unseen line shape may be a real event, and a drop would hide it.
func (p *processorImpl) process(lr plog.LogRecord, host string, t *tally) (drop bool) {
	if lr.Body().Type() != pcommon.ValueTypeStr {
		if keyboardRaw.MatchString(lr.Body().AsString()) {
			t.dropped++
			return true
		}
		lr.Attributes().PutStr(parseAttr, parseFailed)
		t.unparsed++
		return false
	}
	body, hadMark := strings.CutPrefix(lr.Body().Str(), byteOrderMark)
	if hadMark {
		lr.Body().SetStr(body)
	}
	ln, ok := parseLine(body)
	if !ok {
		if keyboardRaw.MatchString(body) {
			t.dropped++
			return true
		}
		lr.Attributes().PutStr(parseAttr, parseFailed)
		t.unparsed++
		return false
	}
	if isKeyboardLine(ln) || ln.marker == "" && p.isNoise(ln.message) {
		t.dropped++
		return true
	}
	p.fill(lr, ln)
	p.lowerAfterClose(lr, sourceOf(host, lr), ln.message)
	t.kept++
	return false
}

// isNoise keeps error text even under a noise prefix: a debug line that reports a failure matters.
func (p *processorImpl) isNoise(msg string) bool {
	for _, prefix := range p.prefixes {
		if strings.HasPrefix(msg, prefix) {
			return !hasErrorWord(msg)
		}
	}
	return false
}

// lowerAfterClose lowers an ERROR line to INFO when it starts with a listed prefix and a closed-connection
// line of its source came within the window before it. A connection line after the last close ends the window.
func (p *processorImpl) lowerAfterClose(lr plog.LogRecord, source, msg string) {
	if len(p.closeTimePrefixes) == 0 {
		return
	}
	at := lr.Timestamp().AsTime()
	switch {
	case isClosedLine(msg):
		p.closed.closed(source, at)
	case eventOf(msg, false) == eventConnect:
		p.closed.reopened(source)
	case lr.SeverityNumber() == plog.SeverityNumberError && hasAnyPrefix(msg, p.closeTimePrefixes) && p.closed.within(source, at, p.closeWindow):
		lr.SetSeverityNumber(plog.SeverityNumberInfo)
		lr.SetSeverityText("INFO")
	}
}

// sourceOf names where a record was read: the host of its resource and its log file.
func sourceOf(host string, lr plog.LogRecord) string {
	return host + "\x00" + strAttr(lr.Attributes(), "log.file.path")
}

func strAttr(m pcommon.Map, key string) string {
	if v, ok := m.Get(key); ok {
		return v.AsString()
	}
	return ""
}

func hasAnyPrefix(msg string, prefixes []string) bool {
	for _, prefix := range prefixes {
		if strings.HasPrefix(msg, prefix) {
			return true
		}
	}
	return false
}

func (p *processorImpl) fill(lr plog.LogRecord, ln line) {
	lr.Body().SetStr(ln.message)
	if when, ok := ln.logTime(p.loc); ok {
		lr.SetTimestamp(pcommon.NewTimestampFromTime(when))
	} else {
		lr.SetTimestamp(lr.ObservedTimestamp())
	}
	number, text := severityOf(ln.message)
	lr.SetSeverityNumber(number)
	lr.SetSeverityText(text)

	attrs := lr.Attributes()
	attrs.PutStr("tightvnc.marker", ln.marker)
	attrs.PutInt("tightvnc.pid", ln.pid)
	attrs.PutInt("tightvnc.tid", ln.tid)
	attrs.PutStr("tightvnc.event", eventOf(ln.message, ln.marker != ""))
	describe(attrs, ln.message)
}
