// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// cspell:ignore macos

package macoslogstreamreceiver

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"

	"go.opentelemetry.io/collector/pdata/plog"
)

// timeLayout is the time stamp of an ndjson record; a parse also takes the fraction after the seconds.
const timeLayout = "2006-01-02 15:04:05-0700"

type lineKind int

const (
	kindRecord lineKind = iota
	kindHeader
	kindMalformed
	kindDropped
	kindFinished
)

// entry holds the fields of one ndjson line that the receiver reads.
type entry struct {
	Timestamp    string      `json:"timestamp"`
	MessageType  string      `json:"messageType"`
	EventType    string      `json:"eventType"`
	EventMessage string      `json:"eventMessage"`
	ProcessID    json.Number `json:"processID"`
	ThreadID     json.Number `json:"threadID"`
	Finished     *int        `json:"finished"`
	// MachTimestamp is the one time of an event that `log stream` and `log show` print alike.
	MachTimestamp json.Number `json:"machTimestamp"`
}

// at returns the event time, or the zero time when the line carries none.
func (e *entry) at() time.Time {
	t, err := time.Parse(timeLayout, e.Timestamp)
	if err != nil {
		return time.Time{}
	}
	return t.UTC()
}

// classify tells a record from the header, the drop notices and the end line that `log` prints.
func classify(line []byte) (lineKind, entry) {
	var e entry
	text := string(bytes.TrimSpace(line))
	switch {
	case strings.HasPrefix(text, "Filtering the log data"):
		return kindHeader, e
	case isDropNotice(text):
		return kindDropped, e
	case !strings.HasPrefix(text, "{") || json.Unmarshal(line, &e) != nil:
		return kindMalformed, e
	case e.EventType == "lossEvent":
		return kindDropped, e
	case e.Finished != nil && e.Timestamp == "":
		return kindFinished, e
	}
	return kindRecord, e
}

func isDropNotice(text string) bool {
	return strings.HasPrefix(text, "===") && strings.Contains(text, "dropped")
}

func severityOf(messageType string) plog.SeverityNumber {
	switch messageType {
	case "Error":
		return plog.SeverityNumberError
	case "Fault":
		return plog.SeverityNumberFatal
	case "Default", "Info":
		return plog.SeverityNumberInfo
	case "Debug":
		return plog.SeverityNumberDebug
	}
	return plog.SeverityNumberUnspecified
}

// readLines calls handle for each non-empty line of input. A line longer than
// limit is dropped and reported with oversize true, without holding it in memory.
func readLines(input io.Reader, limit int, handle func(line []byte, oversize bool)) error {
	reader := bufio.NewReader(input)
	var line []byte
	oversize := false
	for {
		part, err := reader.ReadSlice('\n')
		if !oversize {
			line = append(line, part...)
			oversize = len(bytes.TrimRight(line, "\r\n")) > limit
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if trimmed := bytes.TrimRight(line, "\r\n"); oversize || len(trimmed) > 0 {
			handle(trimmed, oversize)
		}
		line, oversize = line[:0], false
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}
