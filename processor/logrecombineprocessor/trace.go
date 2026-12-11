// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package logrecombineprocessor

import (
	"regexp"
	"strings"
	"time"

	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
)

// Traceback join mode. A stack trace arrives as one record per line, a few microseconds apart,
// with severity 0. Time order in the stream (the buffer key) is the only link to the record
// before it. A Python trace starts at its header line and the joined record takes the severity of
// the ERROR record before it. A Go trace follows its ERROR row, which stays the head.

const (
	stacktraceAttr = "exception.stacktrace"
	errorSeverity  = plog.SeverityNumberError
	pyHeaderLine   = "Traceback (most recent call last):"
)

var (
	// goFuncLine is a function line: no white space, a dot in the name, optional parentheses.
	goFuncLine = regexp.MustCompile(`^[A-Za-z_][\w./@*()\[\]\-,]*$`)
	// goFileLine is a TAB-indented file line that ends in .go:<line>.
	goFileLine = regexp.MustCompile(`^\t.*\.go:\d+$`)
	// pyFinalLine is the exception line that ends a traceback.
	pyFinalLine = regexp.MustCompile(`^[A-Za-z_][\w.]*(: .*)?$`)
	pyChainLine = regexp.MustCompile(`^(The above exception was the direct cause of the following exception:|During handling of the above exception, another exception occurred:)$`)
)

type traceKind int

const (
	pyTrace traceKind = iota + 1
	goTrace
)

// traceSeq is the open trace of one stream: the head record and the lines joined so far.
type traceSeq struct {
	kind      traceKind
	head      plog.LogRecord
	resource  pcommon.Resource
	scope     pcommon.InstrumentationScope
	lines     []string
	size      int
	firstSeen time.Time
	lastSeen  time.Time

	// Python state: the final exception line was taken, or a chain line wants a new header.
	final, wantHeader bool
	// Go state: a function line waits for its file line.
	pendingFn  string
	pendingRec plog.LogRecord
	hasPending bool

	sevNum  plog.SeverityNumber
	sevText string
}

// traceNode is what the processor knows of one stream.
type traceNode struct {
	seq      *traceSeq
	sevNum   plog.SeverityNumber // severity of the last ERROR record, 0 when the last record was none
	sevText  string
	lastSeen time.Time
}

type trace struct {
	nodes map[string]*traceNode
}

func newTrace() *trace { return &trace{nodes: make(map[string]*traceNode)} }

// processTrace takes one record. It returns true when the record is held or joined; false hands
// the record to the normal path, after the open trace of its stream was passed on.
func (p *logsProcessor) processTrace(out plog.Logs, record plog.LogRecord, resource pcommon.Resource, scope pcommon.InstrumentationScope) bool {
	key := p.bufferKey(record, resource)
	if key == "" {
		return false
	}
	now := time.Now()
	node := p.traceNodeFor(out, key, now)
	p.expireTrace(out, node, now)
	node.lastSeen = now
	if record.Body().Type() != pcommon.ValueTypeStr {
		p.flushTraceSeq(out, node)
		node.sevNum, node.sevText = 0, ""
		return false
	}
	text := record.Body().Str()
	if s := node.seq; s != nil && p.takeLine(s, text, record, scope, now) {
		return true
	}
	p.flushTraceSeq(out, node)

	switch {
	case record.SeverityNumber() >= errorSeverity && record.SeverityNumber() <= plog.SeverityNumberFatal4:
		node.sevNum, node.sevText = record.SeverityNumber(), record.SeverityText()
		node.seq = newTraceSeq(goTrace, record, resource, scope, now)
		return true
	case record.SeverityNumber() == plog.SeverityNumberUnspecified && strings.HasPrefix(text, pyHeaderLine):
		s := newTraceSeq(pyTrace, record, resource, scope, now)
		s.lines = []string{text}
		s.size = len(text)
		s.sevNum, s.sevText = node.sevNum, node.sevText
		node.seq = s
		return true
	}
	node.sevNum, node.sevText = 0, ""
	return false
}

func newTraceSeq(kind traceKind, record plog.LogRecord, resource pcommon.Resource, scope pcommon.InstrumentationScope, now time.Time) *traceSeq {
	s := &traceSeq{
		kind:      kind,
		head:      plog.NewLogRecord(),
		resource:  pcommon.NewResource(),
		scope:     pcommon.NewInstrumentationScope(),
		firstSeen: now,
		lastSeen:  now,
	}
	record.CopyTo(s.head)
	resource.CopyTo(s.resource)
	scope.CopyTo(s.scope)
	return s
}

// takeLine adds the line to the open trace when it continues it.
func (p *logsProcessor) takeLine(s *traceSeq, text string, record plog.LogRecord, scope pcommon.InstrumentationScope, now time.Time) bool {
	if record.SeverityNumber() != plog.SeverityNumberUnspecified || s.size+len(text) > p.config.MaxTextSize {
		return false
	}
	var ok bool
	switch s.kind {
	case pyTrace:
		ok = s.takePython(text)
	case goTrace:
		ok = s.takeGo(text, record, scope)
	}
	if ok {
		s.lastSeen = now
	}
	return ok
}

func (s *traceSeq) takePython(text string) bool {
	switch {
	case s.wantHeader:
		if text == "" {
			s.add(text)
			return true
		}
		if strings.HasPrefix(text, pyHeaderLine) {
			s.wantHeader, s.final = false, false
			s.add(text)
			return true
		}
		return false
	case s.final:
		if text == "" {
			s.add(text)
			return true
		}
		if pyChainLine.MatchString(text) {
			s.wantHeader = true
			s.add(text)
			return true
		}
		return false
	case text != "" && (text[0] == ' ' || text[0] == '\t'):
		s.add(text)
		return true
	case len(s.lines) > 1 && pyFinalLine.MatchString(text):
		s.final = true
		s.add(text)
		return true
	}
	return false
}

func (s *traceSeq) takeGo(text string, record plog.LogRecord, scope pcommon.InstrumentationScope) bool {
	if scope.Name() != "" {
		return false
	}
	if s.hasPending {
		if !goFileLine.MatchString(text) {
			return false
		}
		s.add(s.pendingFn)
		s.add(text)
		s.hasPending = false
		return true
	}
	if !strings.Contains(text, ".") || !goFuncLine.MatchString(text) {
		return false
	}
	s.pendingFn, s.hasPending = text, true
	s.pendingRec = plog.NewLogRecord()
	record.CopyTo(s.pendingRec)
	return true
}

func (s *traceSeq) add(text string) {
	s.lines = append(s.lines, text)
	s.size += len(text) + 1
}

func (p *logsProcessor) traceNodeFor(out plog.Logs, key string, now time.Time) *traceNode {
	t := p.trace
	node, ok := t.nodes[key]
	if !ok {
		node = &traceNode{lastSeen: now}
		t.nodes[key] = node
		if len(t.nodes) > p.config.MaxSources {
			p.evictTraceNode(out, key)
		}
	}
	return node
}

func (p *logsProcessor) evictTraceNode(out plog.Logs, keep string) {
	var oldestKey string
	var oldest time.Time
	for key, n := range p.trace.nodes {
		if key != keep && (oldestKey == "" || n.lastSeen.Before(oldest)) {
			oldestKey, oldest = key, n.lastSeen
		}
	}
	if oldestKey == "" {
		return
	}
	p.flushTraceSeq(out, p.trace.nodes[oldestKey])
	delete(p.trace.nodes, oldestKey)
}

// expireTrace passes on the open trace when it is older than the gap or the maximum time, and
// forgets the ERROR severity when the stream was silent for longer than the gap.
func (p *logsProcessor) expireTrace(out plog.Logs, node *traceNode, now time.Time) {
	if s := node.seq; s != nil && (now.Sub(s.lastSeen) > p.config.GapTimeout || now.Sub(s.firstSeen) > p.config.MaxTimeout) {
		p.flushTraceSeq(out, node)
	}
	if now.Sub(node.lastSeen) > p.config.GapTimeout {
		node.sevNum, node.sevText = 0, ""
	}
}

// flushTraceSeq passes on the open trace of a node, joined when it has lines. A function line that
// waited for a file line goes out as its own record, after the trace.
func (p *logsProcessor) flushTraceSeq(out plog.Logs, node *traceNode) {
	s := node.seq
	if s == nil {
		return
	}
	node.seq = nil
	if len(s.lines) > 0 && (s.kind == goTrace || len(s.lines) > 1) {
		if s.kind == pyTrace && s.sevNum != plog.SeverityNumberUnspecified {
			s.head.SetSeverityNumber(s.sevNum)
			s.head.SetSeverityText(s.sevText)
		}
		s.head.Attributes().PutStr(stacktraceAttr, strings.Join(s.lines, "\n"))
	}
	p.addRecordToLogs(out, s.head, s.resource, s.scope)
	if s.hasPending {
		p.addRecordToLogs(out, s.pendingRec, s.resource, s.scope)
	}
}

// flushStaleTrace passes on the traces that are older than the gap or the maximum time.
func (p *logsProcessor) flushStaleTrace(out plog.Logs, now time.Time) {
	for _, node := range p.trace.nodes {
		p.expireTrace(out, node, now)
	}
}

// flushAllTrace passes on every open trace.
func (p *logsProcessor) flushAllTrace(out plog.Logs) {
	for _, node := range p.trace.nodes {
		p.flushTraceSeq(out, node)
	}
}
