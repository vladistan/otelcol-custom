// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// cspell:ignore macos macosunified

package logshapeprocessor

import (
	"encoding/json"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"go.opentelemetry.io/collector/pdata/pcommon"
)

const macosUnifiedSource = "macos.unified"

// macosUnifiedTimeLayout is the time stamp of a unified log record, "2026-12-01 23:36:01.016401-0500".
// A parse also takes a fraction of any length, or none, after the seconds.
const macosUnifiedTimeLayout = "2006-01-02 15:04:05-0700"

// macosUnifiedLevels maps messageType to the level word of the severity table; any other value leaves the
// severity unset.
var macosUnifiedLevels = map[string]string{
	"Error": "error", "Fault": "fatal", "Default": "info", "Info": "info", "Debug": "debug",
}

// macosUnifiedBranch shapes one line of the macOS unified log as the receiver writes it in ndjson form:
// the Body is that JSON object. The result has the message as Body, the line time, the severity and a
// few attributes; the binary detail (backtrace, image ids, program counter, Mach time) is dropped.
type macosUnifiedBranch struct {
	maxBytes int
}

func newMacOSUnifiedBranch(cfg MacOSUnifiedConfig) *macosUnifiedBranch {
	return &macosUnifiedBranch{maxBytes: cfg.MessageMaxBytes}
}

func (*macosUnifiedBranch) name() string { return "macosunified" }

func (*macosUnifiedBranch) claims(r *rec) bool { return sourceOf(r.lr, r.res) == macosUnifiedSource }

// unifiedLine holds the fields of a record the branch reads. The ids are numbers that may exceed the
// signed 64-bit range, so they stay json.Number.
type unifiedLine struct {
	MessageType      string      `json:"messageType"`
	EventType        string      `json:"eventType"`
	FormatString     string      `json:"formatString"`
	EventMessage     string      `json:"eventMessage"`
	UserID           json.Number `json:"userID"`
	ActivityID       json.Number `json:"activityIdentifier"`
	Subsystem        string      `json:"subsystem"`
	Category         string      `json:"category"`
	ThreadID         json.Number `json:"threadID"`
	ProcessID        json.Number `json:"processID"`
	ProcessImagePath string      `json:"processImagePath"`
	SenderImagePath  string      `json:"senderImagePath"`
	BootUUID         string      `json:"bootUUID"`
	Timestamp        string      `json:"timestamp"`
	TraceID          json.Number `json:"traceID"`
}

func (b *macosUnifiedBranch) parse(r *rec) error {
	var l unifiedLine
	if err := json.Unmarshal([]byte(r.body), &l); err != nil {
		return &unparsedError{reason: "the body is not a unified log JSON object: " + err.Error()}
	}
	text := l.EventMessage
	if text == "" {
		text = l.FormatString
	}
	if text == "" {
		return &unparsedError{reason: "the record has no eventMessage and no formatString"}
	}
	a := r.lr.Attributes()
	text, cut := capText(text, b.maxBytes)
	if cut {
		a.PutBool("macos.message.truncated", true)
	}
	r.lr.Body().SetStr(text)
	if t, err := time.Parse(macosUnifiedTimeLayout, l.Timestamp); err == nil {
		r.lr.SetTimestamp(pcommon.NewTimestampFromTime(t.UTC()))
	}
	if word, ok := macosUnifiedLevels[l.MessageType]; ok {
		applyLevel(r.lr, wordLevel(word))
	}
	b.putAttributes(a, &l)
	putProcessService(r.res, a)
	return nil
}

// putAttributes writes the attributes the record gives; a field that is missing or empty gives none.
func (*macosUnifiedBranch) putAttributes(a pcommon.Map, l *unifiedLine) {
	putJSONInt(a, "process.pid", l.ProcessID)
	putNonEmpty(a, "process.executable.path", l.ProcessImagePath)
	if l.ProcessImagePath != "" {
		putNonEmpty(a, "process.executable.name", path.Base(l.ProcessImagePath))
	}
	putJSONInt(a, "thread.id", l.ThreadID)
	putNonEmpty(a, "user.id", l.UserID.String())
	putNonEmpty(a, "macos.subsystem", l.Subsystem)
	putNonEmpty(a, "macos.category", l.Category)
	putNonEmpty(a, "macos.event_type", l.EventType)
	putNonEmpty(a, "macos.sender.path", l.SenderImagePath)
	if id := l.ActivityID.String(); id != "" && strings.Trim(id, "0") != "" {
		a.PutStr("macos.activity_id", id)
	}
	putNonEmpty(a, "macos.trace_id", l.TraceID.String())
	putNonEmpty(a, "boot.id", l.BootUUID)
}

// putProcessService names the service after process.executable.name when the resource has no service.name.
func putProcessService(res pcommon.Resource, a pcommon.Map) {
	name, ok := a.Get("process.executable.name")
	if !ok || name.Str() == "" {
		return
	}
	if v, ok := res.Attributes().Get("service.name"); ok && v.AsString() != "" {
		return
	}
	res.Attributes().PutStr("service.name", name.Str())
}

// putJSONInt writes a number that fits a signed 64-bit integer as an integer; any other value gives none.
func putJSONInt(a pcommon.Map, key string, n json.Number) {
	if v, err := strconv.ParseInt(n.String(), 10, 64); err == nil {
		a.PutInt(key, v)
	}
}

// capText cuts text to max bytes on a character boundary and reports whether it cut.
func capText(text string, max int) (string, bool) {
	if len(text) <= max {
		return text, false
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut], true
}
