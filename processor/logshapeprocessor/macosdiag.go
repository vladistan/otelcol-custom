// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// cspell:ignore macos macosdiag

package logshapeprocessor

import (
	"encoding/json"
	"errors"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"go.opentelemetry.io/collector/pdata/pcommon"
)

const macosDiagSource = "macos.diag"

// Report kinds, named as the file extension of the report.
const (
	diagIPS   = "ips"
	diagCrash = "crash"
	diagDiag  = "diag"
	diagPanic = "panic"
)

// macosDiagTimeLayouts are the time stamps of a report: two or three fractional digits, or none.
var macosDiagTimeLayouts = []string{"2006-01-02 15:04:05.00 -0700", "2006-01-02 15:04:05.000 -0700", "2006-01-02 15:04:05 -0700"}

// macosDiagBranch shapes a macOS crash report: one record holds the text of one report file. The Body is a
// short summary and the text is kept, under a byte cap, in log.record.original.
type macosDiagBranch struct {
	maxBytes, panicMaxBytes int
}

func newMacOSDiagBranch(cfg MacOSDiagConfig) *macosDiagBranch {
	return &macosDiagBranch{maxBytes: cfg.OriginalMaxBytes, panicMaxBytes: cfg.PanicSummaryMaxBytes}
}

func (*macosDiagBranch) name() string { return "macosdiag" }

func (*macosDiagBranch) claims(r *rec) bool { return sourceOf(r.lr, r.res) == macosDiagSource }

// diagReport is what a report text gives: the process, its bug type, the system, the time and the
// exception, panic string or event.
type diagReport struct {
	kind, name, bugType, os, stamp, detail string
	// panicString is the macOSPanicString of an .ips body, empty when there is none.
	panicString string
}

func (b *macosDiagBranch) parse(r *rec) error {
	rep, ok := parseDiagReport(reportKind(r), r.body)
	if !ok {
		return errors.New("not a macOS report")
	}
	a := r.lr.Attributes()
	b.keepText(a, r.body)
	a.PutStr("macos.report.kind", rep.kind)
	putNonEmpty(a, "process.executable.name", rep.name)
	putNonEmpty(a, "macos.report.bug_type", rep.bugType)
	putNonEmpty(a, "os.description", rep.os)
	if t, ok := parseDiagTime(rep.stamp); ok {
		r.lr.SetTimestamp(pcommon.NewTimestampFromTime(t))
	}
	if rep.kind == diagDiag {
		applyLevel(r.lr, wordLevel("warn"))
	} else {
		applyLevel(r.lr, wordLevel("error"))
	}
	b.putPanic(a, rep.panicString)
	r.lr.Body().SetStr(rep.summary())
	putProcessService(r.res, a)
	putFileService(r)
	return nil
}

// panicKinds maps text of the first panic line to a kind; the first match wins, compared in lower case.
var panicKinds = []struct{ text, kind string }{
	{"nmipi for unresponsive processor: tlb flush timeout", "nmipi_tlb_flush_timeout"},
	{"watchdog timeout", "watchdog_timeout"},
	{"kernel trap at", "kernel_trap"},
}

// putPanic sets macos.panic.summary, .cpu and .kind from the first line of a panic string.
// The cpu is read from "Panic(CPU N," and the kind from the text after "): ".
func (b *macosDiagBranch) putPanic(a pcommon.Map, panicString string) {
	first := firstLine(panicString)
	if first == "" {
		return
	}
	a.PutStr("macos.panic.summary", cutOnRune(first, b.panicMaxBytes))
	rest := first
	if m := panicCPURe.FindStringSubmatch(first); m != nil {
		if n, err := strconv.ParseInt(m[1], 10, 64); err == nil {
			a.PutInt("macos.panic.cpu", n)
		}
	}
	if _, after, ok := strings.Cut(first, "): "); ok {
		rest = after
	}
	rest = strings.ToLower(rest)
	for _, k := range panicKinds {
		if strings.Contains(rest, k.text) {
			a.PutStr("macos.panic.kind", k.kind)
			return
		}
	}
}

var panicCPURe = regexp.MustCompile(`^Panic\(CPU (\d+)[,)]`)

// cutOnRune cuts s to at most max bytes without splitting a character.
func cutOnRune(s string, max int) string {
	if len(s) <= max {
		return s
	}
	for max > 0 && !utf8.RuneStart(s[max]) {
		max--
	}
	return s[:max]
}

// keepText writes the report text to log.record.original, cut at the cap on a character boundary.
func (b *macosDiagBranch) keepText(a pcommon.Map, text string) {
	if _, ok := a.Get(originalKey); ok {
		return
	}
	if len(text) > b.maxBytes {
		cut := b.maxBytes
		for cut > 0 && !utf8.RuneStart(text[cut]) {
			cut--
		}
		a.PutStr(originalKey, text[:cut])
		a.PutBool(originalKey+".truncated", true)
		return
	}
	a.PutStr(originalKey, text)
}

// summary is "<name> <label>, <os>, <time>" and ": <detail>" when the report has one.
func (rep diagReport) summary() string {
	label := rep.kind
	if rep.kind == diagIPS && rep.bugType != "" {
		label = "bug_type " + rep.bugType
	}
	head := strings.TrimSpace(rep.name + " " + label)
	parts := []string{head}
	for _, p := range []string{rep.os, rep.stamp} {
		if p != "" {
			parts = append(parts, p)
		}
	}
	out := strings.Join(parts, ", ")
	if rep.detail != "" {
		out += ": " + rep.detail
	}
	return out
}

func reportFile(r *rec) string {
	for _, key := range []string{"log.file.name", "log.file.path"} {
		if v, ok := r.lr.Attributes().Get(key); ok && v.Str() != "" {
			return v.Str()
		}
	}
	return ""
}

// diagFileRe captures the text before the time stamp of a report file name.
var diagFileRe = regexp.MustCompile(`^(.+?)_\d{4}-\d{2}-\d{2}-\d{6}_`)

// putFileService names the service after the report file when nothing else has named it.
func putFileService(r *rec) {
	if v, ok := r.res.Attributes().Get("service.name"); ok && v.AsString() != "" {
		return
	}
	if m := diagFileRe.FindStringSubmatch(path.Base(reportFile(r))); m != nil {
		r.res.Attributes().PutStr("service.name", m[1])
	}
}

func reportKind(r *rec) string {
	file := reportFile(r)
	switch strings.ToLower(path.Ext(file)) {
	case ".ips":
		return diagIPS
	case ".crash":
		return diagCrash
	case ".diag":
		return diagDiag
	case ".panic":
		return diagPanic
	}
	switch {
	case strings.HasPrefix(r.body, "{"):
		return diagIPS
	case strings.HasPrefix(r.body, "panic("):
		return diagPanic
	case strings.HasPrefix(r.body, "Process:"):
		return diagCrash
	}
	return diagDiag
}

func parseDiagReport(kind, text string) (diagReport, bool) {
	switch kind {
	case diagIPS:
		return parseIPS(text)
	case diagPanic:
		return parsePanic(text)
	}
	return parseDiagText(kind, text)
}

// ipsHeader is the first line of an .ips file.
type ipsHeader struct {
	AppName   string `json:"app_name"`
	Name      string `json:"name"`
	BugType   string `json:"bug_type"`
	OSVersion string `json:"os_version"`
	Timestamp string `json:"timestamp"`
}

// ipsBody holds the exception of an .ips body; a body that does not parse gives no detail.
type ipsBody struct {
	// MacOSPanicString stays raw so that a value of another type loses only the panic string.
	MacOSPanicString json.RawMessage `json:"macOSPanicString"`
	Exception        struct {
		Type   string `json:"type"`
		Signal string `json:"signal"`
	} `json:"exception"`
}

func parseIPS(text string) (diagReport, bool) {
	line, rest, _ := strings.Cut(text, "\n")
	var h ipsHeader
	if err := json.Unmarshal([]byte(line), &h); err != nil {
		return diagReport{}, false
	}
	rep := diagReport{kind: diagIPS, name: h.AppName, bugType: h.BugType, os: h.OSVersion, stamp: h.Timestamp}
	if rep.name == "" {
		rep.name = h.Name
	}
	if rep.name == "" && rep.bugType == "" && rep.stamp == "" {
		return diagReport{}, false
	}
	var b ipsBody
	bridge := strings.HasPrefix(h.OSVersion, bridgeOSPrefix)
	if json.Unmarshal([]byte(rest), &b) != nil {
		return rep, !bridge
	}
	_ = json.Unmarshal(b.MacOSPanicString, &rep.panicString)
	if bridge && firstLine(rep.panicString) == "" {
		return diagReport{}, false
	}
	if b.Exception.Type != "" {
		rep.detail = b.Exception.Type
		if b.Exception.Signal != "" {
			rep.detail += " (" + b.Exception.Signal + ")"
		}
	}
	return rep, true
}

// parseDiagText reads the "Key: value" lines of a .crash or .diag report.
func parseDiagText(kind, text string) (diagReport, bool) {
	rep := diagReport{kind: kind}
	nameKey, detailKey := "Process", "Exception Type"
	if kind == diagDiag {
		nameKey, detailKey = "Command", "Event"
	}
	for _, line := range strings.Split(text, "\n") {
		key, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		val = strings.TrimSpace(val)
		switch strings.TrimSpace(key) {
		case nameKey:
			if rep.name == "" {
				rep.name = trimPID(val)
			}
		case "OS Version":
			if rep.os == "" {
				rep.os = val
			}
		case "Date/Time":
			if rep.stamp == "" {
				rep.stamp = val
			}
		case detailKey:
			if rep.detail == "" {
				rep.detail = val
			}
		}
	}
	if rep.name == "" && rep.stamp == "" {
		return diagReport{}, false
	}
	return rep, true
}

// trimPID cuts the " [pid]" that follows a crash report process name.
func trimPID(s string) string {
	if i := strings.LastIndex(s, " ["); i > 0 && strings.HasSuffix(s, "]") {
		return s[:i]
	}
	return s
}

// parsePanic reads a kernel panic report: the panic string of the first panic( line, the OS build and the time.
func parsePanic(text string) (diagReport, bool) {
	rep := diagReport{kind: diagPanic, name: "kernel"}
	found := false
	for _, line := range strings.Split(text, "\n") {
		switch {
		case !found && strings.HasPrefix(line, "panic("):
			found = true
			rep.detail = panicString(line)
		case strings.HasPrefix(line, "OS version:"):
			rep.os = "OS " + strings.TrimSpace(strings.TrimPrefix(line, "OS version:"))
		case strings.HasPrefix(line, "Date/Time:"):
			rep.stamp = strings.TrimSpace(strings.TrimPrefix(line, "Date/Time:"))
		}
	}
	return rep, found
}

// panicString is the quoted text of a panic( line, without the trailing source reference.
func panicString(line string) string {
	_, after, ok := strings.Cut(line, `"`)
	if !ok {
		return strings.TrimSpace(strings.TrimPrefix(line, "panic"))
	}
	if i := strings.LastIndex(after, `"`); i >= 0 {
		after = after[:i]
	}
	return after
}

func parseDiagTime(s string) (time.Time, bool) {
	for _, layout := range macosDiagTimeLayouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

// bridgeOSPrefix starts the os_version of a Bridge OS report ("Bridge OS 11.0 (...)" in a real
// report), which must hold a panic string. The match is exact: "BridgeOS" is an ordinary report.
const bridgeOSPrefix = "Bridge OS"

// firstLine is the text before the first line break, without a leading byte order mark and without
// surrounding white space; a line of only white space is empty.
func firstLine(s string) string {
	first, _, _ := strings.Cut(strings.TrimPrefix(s, "\ufeff"), "\n")
	return strings.TrimSpace(first)
}
