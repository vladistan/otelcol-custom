// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package logrecombineprocessor

import (
	"strings"
	"time"

	"go.opentelemetry.io/collector/pdata/plog"
)

// The legacy buffer path joins lines with no timestamp. A buffer that holds a Python traceback ends at
// the exception line, keeps joining frame rows past the size limit, and takes empty ERROR rows without
// adding text. The traceback join of trace.go is a separate mode.

// holdsTraceback reports whether the text has a line that starts with a space or a TAB, or the
// header line of a Python traceback.
func holdsTraceback(text string) bool {
	for _, line := range strings.Split(text, "\n") {
		if isFrameLine(line) || strings.HasPrefix(line, pyHeaderLine) {
			return true
		}
	}
	return false
}

// isFrameLine reports whether the line is empty or indented, as the lines inside a traceback are.
func isFrameLine(line string) bool {
	return line == "" || line[0] == ' ' || line[0] == '\t'
}

// sizeLimitEndsBefore reports whether a traceback buffer that reached the size limit ends before the
// line, which is neither a frame nor the exception line.
func (p *logsProcessor) sizeLimitEndsBefore(buf *bufferedEntry, line string) bool {
	if !holdsTraceback(buf.combinedTo) || isFrameLine(line) || pyFinalLine.MatchString(line) {
		return false
	}
	lines := strings.Count(buf.combinedTo, p.config.CombineWith) + 1
	return lines >= p.config.MaxBatchSize || (p.config.MaxTextSize > 0 && len(buf.combinedTo) >= p.config.MaxTextSize)
}

// closeTraceback passes on a buffer that ended at its exception line. A severity below ERROR becomes
// ERROR; ERROR or above stays.
func (p *logsProcessor) closeTraceback(out plog.Logs, key string, buf *bufferedEntry) {
	if buf.record.SeverityNumber() < plog.SeverityNumberError {
		buf.record.SetSeverityNumber(plog.SeverityNumberError)
		buf.record.SetSeverityText("ERROR")
	}
	p.addEntryToLogs(out, buf)
	delete(p.buffers, key)
}

// joinEmptyRow takes an empty ERROR row into the open traceback buffer of its source, with no text.
// It reports whether the row was taken.
func (p *logsProcessor) joinEmptyRow(record plog.LogRecord, key string, now time.Time) bool {
	buf, ok := p.buffers[key]
	if !ok || record.SeverityNumber() < plog.SeverityNumberError || now.Sub(buf.lastSeen) > p.config.GapTimeout || !holdsTraceback(buf.combinedTo) {
		return false
	}
	buf.lastSeen = now
	return true
}
