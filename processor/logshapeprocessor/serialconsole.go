// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package logshapeprocessor

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"

	"github.com/vladistan/otelcol-custom/processor/logshapeprocessor/internal/klog"
	"github.com/vladistan/otelcol-custom/shape/severity"
	"github.com/vladistan/otelcol-custom/shape/strip"
)

const serialHostLabel = "gcp.label.compute.googleapis.com/resource_name"

var (
	okMark     = regexp.MustCompile(`^\[\s*OK\s*\]`)
	failedMark = regexp.MustCompile(`^\[\s*FAILED\s*\]`)
	jobMark    = regexp.MustCompile(`^\[\s*\*+\s*\].*running`)
)

// serialConsoleBranch shapes GCE serial console records: unescaped text without ANSI,
// host from the instance label, service and severity from the tag[pid] part or the
// shape of the line. docs/log-shaping.md lists the rules.
type serialConsoleBranch struct{ klog *klogBranch }

func newSerialConsoleBranch(cfg KlogConfig) *serialConsoleBranch {
	return &serialConsoleBranch{klog: newKlogBranch(cfg)}
}

func (*serialConsoleBranch) name() string { return "serialconsole" }

func (*serialConsoleBranch) claims(r *rec) bool {
	if r.body == "" && r.lr.Body().Type() != pcommon.ValueTypeStr {
		return false
	}
	return strings.Contains(attrText(r.lr.Attributes(), "cloud.resource_id"), "serialconsole.googleapis.com") ||
		strings.Contains(attrText(r.res.Attributes(), "cloud.resource_id"), "serialconsole.googleapis.com")
}

// A GKE node line: a UTC timestamp, the node, then tag[pid]: and the text.
var (
	taggedLine = regexp.MustCompile(`(?s)^\d{4}-\d\d-\d\dT[\d:.]+\+0000 \S+ ([^\s\[\]:]+)\[(\d+)\]: (.*)$`)
	levelKey   = regexp.MustCompile(`(?:^|\s)level="?(\w+)`)
	msgKey     = regexp.MustCompile(`(?:^|\s)msg=(?:"((?:[^"\\]|\\.)*)"|(\S+))`)
	shaEntry   = `[\w./-]+[=:]sha256:[0-9a-f]{64}`
	shaEntries = regexp.MustCompile(shaEntry + `(?:[,\s]+` + shaEntry + `)+`)
	shaOne     = regexp.MustCompile(shaEntry)
)

// serialTagged is a node line split at its tag.
type serialTagged struct {
	service string
	pid     int64
	text    string
}

func splitTagged(text string) (serialTagged, bool) {
	m := taggedLine.FindStringSubmatch(text)
	if m == nil {
		return serialTagged{}, false
	}
	pid, err := strconv.ParseInt(m[2], 10, 64)
	if err != nil {
		return serialTagged{}, false
	}
	return serialTagged{service: m[1], pid: pid, text: m[3]}, true
}

// taggedBody is the msg= value without its quotes, else the whole text, with sha256 label runs counted.
// The value ends at its closing quote with or without the label; escaped quotes are removed only with it.
func taggedBody(text string, isEscaped bool) string {
	body := text
	if m := msgKey.FindStringSubmatch(text); m != nil {
		body = m[1] + m[2]
		if isEscaped {
			body = strings.ReplaceAll(body, `\"`, `"`)
		}
		// A wrapped line has no closing quote: keep all that follows msg=".
		if strings.HasPrefix(m[2], `"`) {
			body = text[msgKey.FindStringSubmatchIndex(text)[4]+1:]
		}
	}
	return shaEntries.ReplaceAllStringFunc(body, func(run string) string {
		return fmt.Sprintf("[%d sha256 labels]", len(shaOne.FindAllString(run, -1)))
	})
}

// textEscapedLabel is the record label the log API sets when the console text is escaped.
const textEscapedLabel = "gcp.label.is_text_escaped"

var (
	klogHeader = regexp.MustCompile(`^([IWEF])\d{4} \d\d:\d\d:\d\d\.\d+\s+\d+ \S+:\d+\] `)
	klogWord   = map[string]string{"I": "info", "W": "warn", "E": "error", "F": "fatal"}
	quoteLayer = strings.NewReplacer(`\\`, `\`, `\"`, `"`)
)

// textEscaped reports whether the record says its text is escaped, as a bool or as the text true.
func textEscaped(a pcommon.Map) bool {
	v, ok := a.Get(textEscapedLabel)
	if !ok {
		return false
	}
	switch v.Type() {
	case pcommon.ValueTypeBool:
		return v.Bool()
	case pcommon.ValueTypeStr:
		return strings.EqualFold(v.Str(), "true")
	}
	return false
}

// unescapeQuotes peels up to three layers of escaped quotes. It stops once the first quote of the text
// is not escaped, so the escaped quotes inside a quoted value stay.
func unescapeQuotes(text string) string {
	for range 3 {
		i := strings.IndexByte(text, '"')
		if i <= 0 || text[i-1] != '\\' {
			return text
		}
		text = quoteLayer.Replace(text)
	}
	return text
}

func markerLevel(text string) severity.Level {
	switch {
	case okMark.MatchString(text):
		return wordLevel("info")
	case failedMark.MatchString(text):
		return wordLevel("error")
	case jobMark.MatchString(text):
		return wordLevel("warn")
	}
	return severity.Level{}
}

// shapeKlog hands the text of a tagged line to the klog branch when it starts with a klog header with a
// valid date. The tag keeps the service and the pid; the raw console text stays in log.record.original.
func (b *serialConsoleBranch) shapeKlog(r *rec, t serialTagged) bool {
	if !klogHeader.MatchString(t.text) {
		return false
	}
	info := klog.ParseKlog(t.text)
	if info == nil {
		return false
	}
	if _, err := b.klog.timestamp(r.lr, info.MonthDay, info.Clock); err != nil {
		return false
	}
	if textEscaped(r.lr.Attributes()) {
		info.Message = dropEscapes(info.Message)
		for i := range info.Pairs {
			info.Pairs[i].Value = dropEscapes(info.Pairs[i].Value)
		}
	}
	raw := r.body
	num, word := r.lr.SeverityNumber(), r.lr.SeverityText()
	r.body, r.memo = t.text, info
	err := b.klog.parse(r)
	r.body, r.memo = raw, nil
	if err != nil {
		return false
	}
	if num != plog.SeverityNumberUnspecified || word != "" {
		r.lr.SetSeverityNumber(num)
		r.lr.SetSeverityText(word)
	}
	a := r.lr.Attributes()
	a.PutInt("process.pid", t.pid)
	a.PutStr(originalKey, raw)
	if host := attrText(a, serialHostLabel); host != "" {
		r.res.Attributes().PutStr("host.name", host)
	}
	return true
}

func (b *serialConsoleBranch) parse(r *rec) error {
	text := strip.SerialConsole(r.body)
	level := markerLevel(text)
	body := text
	a := r.lr.Attributes()
	if t, ok := splitTagged(text); ok {
		if strings.HasPrefix(t.text, serialportLogMark) {
			setService(r.res, serialportLogService)
		}
		setService(r.res, t.service)
		a.PutInt("process.pid", t.pid)
		if textEscaped(a) {
			t.text = unescapeQuotes(t.text)
		}
		if b.shapeKlog(r, t) {
			return nil
		}
		body = taggedBody(t.text, textEscaped(a))
		if m := levelKey.FindStringSubmatch(t.text); m != nil {
			level = wordLevel(m[1])
		} else if m := klogHeader.FindStringSubmatch(t.text); m != nil {
			level = wordLevel(klogWord[m[1]])
		} else if m := dateLevel.FindStringSubmatch(t.text); m != nil {
			level = wordLevel(m[1])
		} else if strings.HasPrefix(t.text, serialportLogMark) {
			level = wordLevel("info")
		} else if level == (severity.Level{}) && containerd.MatchString(t.text) {
			level = wordLevel("info")
		}
	} else {
		level = shapeUntagged(r, text, level)
	}
	if textEscaped(a) {
		body = dropEscapes(body)
	}
	a.PutStr("log.record.original", r.body)
	if host := attrText(a, serialHostLabel); host != "" {
		r.res.Attributes().PutStr("host.name", host)
	}
	if r.lr.SeverityNumber() == plog.SeverityNumberUnspecified && r.lr.SeverityText() == "" {
		applyLevel(r.lr, level)
	}
	r.lr.Body().SetStr(body)
	return nil
}

const (
	serialportLogMark    = "[cloud.kubernetes.monitoring.proto.SerialportLog]"
	serialportLogService = "serialportlog"
)

var (
	dateLevel   = regexp.MustCompile(`^\d{4}-\d\d-\d\d \d\d:\d\d:\d\d\S*(?:\s+(?:[+-]\d\d:?\d\d|[A-Z]{2,5}))?\s+(DEBUG|INFO|WARN|WARNING|ERROR|CRITICAL|FATAL)\b`)
	escapedMark = regexp.MustCompile(`\\+(["'])`)
	kernelLine  = regexp.MustCompile(`^\[\s*\d+\.\d+\]\s+(?:([\w./@-]+)\[(\d+)\]:)?`)
	dependMark  = regexp.MustCompile(`^\[\s*DEPEND\s*\]`)
	systemdMark = regexp.MustCompile(`^\[\s*(?:OK|FAILED|DEPEND|\*+)\s*\]`)
	// systemdVerb is a progress verb; the first word after it is the thing the verb acts on.
	systemdVerb = regexp.MustCompile(`^(?:Starting|Stopping|Mounting|Unmounting|Started|Stopped target|Stopped|Mounted|Unmounted|Reached|Finished|Activating|Deactivating|Reloading|Reloaded|Listening on|Created slice) (\S+)`)
	plainWord   = regexp.MustCompile(`^[a-z]+$`)
	// kernelInfoAllowList is the allow-list of kernel lines that report a normal change: a CPU going online or
	// offline, and a link or carrier coming or going.
	kernelInfoAllowList = regexp.MustCompile(`(?i)\bCPU ?\d+\b.*\b(?:online|offline)\b|\blink (?:is |becomes )?(?:up|ready)\b|\bcarrier (?:acquired|lost|on|off)\b`)
	// kernelInfoPrograms lists the programs whose tagged kernel lines are all normal progress: the image
	// retag program writes its tag lines, bare digests and a containerd deprecation notice this way.
	kernelInfoPrograms = map[string]bool{"retag-preloaded-images.sh": true}
	containerd         = regexp.MustCompile(`XXX_(?:unrecognized|sizecache|NoUnkeyedLiteral)|io\.containerd|containerd\.io|module=containerd|TaskIO\{|sha256:[0-9a-f]{64}`)
	firmware           = regexp.MustCompile(`^(?:PciBus:|InstallProtocolInterface:|BAR\[\d+\]:)`)
	// firmwareBootTpm matches anchored UEFI boot menu and TPM lines.
	firmwareBootTpm = regexp.MustCompile(`^(?:Select Item: (?:\d+|0x[0-9A-Fa-f]+)(?: x (?:\d+|0x[0-9A-Fa-f]+))?(?:[^0-9A-Za-z]|$)|LogFormat - \d+ x [0-9A-Fa-f]+|Tcg2Protocol = |Dxe\w*MeasureBootHandler - Success|Supported PCRs - Count|GetSupportedAndActivePcrs - Count|ReadPcr - (?:\d+|HashAlg = )|None of Tcg2Protocol/CcMeasurementProtocol is installed\.)`)
)

// dropEscapes removes the backslashes left before quotes. Text holding JSON keeps them.
func dropEscapes(s string) string {
	if strings.Contains(s, `{"`) {
		return s
	}
	return escapedMark.ReplaceAllString(s, "$1")
}

// setService sets service.name unless the resource has one.
func setService(res pcommon.Resource, name string) {
	if attrText(res.Attributes(), serviceKey) == "" {
		res.Attributes().PutStr(serviceKey, name)
	}
}

// isSystemdProgress reports a systemd progress line without a marker. A verb followed by a plain lower-case
// word is prose ("Starting point of text") unless the line ends as a sentence does.
func isSystemdProgress(text string) bool {
	m := systemdVerb.FindStringSubmatch(text)
	if m == nil {
		return false
	}
	if !plainWord.MatchString(m[1]) {
		return true
	}
	return strings.HasSuffix(strings.TrimRight(text, " \r\n"), ".")
}

// shapeUntagged names the service of a line with no tag[pid] and returns its severity.
func shapeUntagged(r *rec, text string, level severity.Level) severity.Level {
	if strings.HasPrefix(text, serialportLogMark) {
		setService(r.res, serialportLogService)
		return wordLevel("info")
	}
	if m := kernelLine.FindStringSubmatch(text); m != nil {
		service := "kernel"
		if m[1] != "" {
			service = m[1]
			if pid, err := strconv.ParseInt(m[2], 10, 64); err == nil {
				r.lr.Attributes().PutInt("process.pid", pid)
			}
		}
		setService(r.res, service)
		if level == (severity.Level{}) && (kernelInfoPrograms[m[1]] || kernelInfoAllowList.MatchString(text[len(m[0]):])) {
			return wordLevel("info")
		}
		return level
	}
	if m := dateLevel.FindStringSubmatch(text); m != nil {
		return wordLevel(m[1])
	}
	unset := level == severity.Level{}
	switch {
	case systemdMark.MatchString(text) || isSystemdProgress(text):
		setService(r.res, "systemd")
		if dependMark.MatchString(text) {
			return wordLevel("warn")
		}
	case containerd.MatchString(text):
		setService(r.res, "containerd")
		if m := levelKey.FindStringSubmatch(text); m != nil {
			return wordLevel(m[1])
		}
	case firmware.MatchString(text):
		setService(r.res, "firmware")
		return level
	case firmwareBootTpm.MatchString(text):
		setService(r.res, "firmware")
	default:
		return level
	}
	if unset {
		return wordLevel("info")
	}
	return level
}

// cursorOnly reports a record that holds only the ESC M cursor code.
func cursorOnly(body string) bool {
	return strings.TrimSpace(strip.Unescape(body)) == "\x1bM"
}
