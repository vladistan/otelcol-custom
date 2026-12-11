// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// cspell:ignore macos macosunified
package logshapeprocessor

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/processor/processortest"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

// Every record below is INVENTED: it has the fields of one line of the unified log in ndjson form, with
// made-up names, paths, ids and times. No line of a real log is used.

// unifiedFields is an invented record with every field the receiver writes.
func unifiedFields() map[string]any {
	return map[string]any{
		"timezoneName":             "",
		"messageType":              "Error",
		"eventType":                "logEvent",
		"source":                   nil,
		"formatString":             "%{public}s failed with %d",
		"userID":                   501,
		"activityIdentifier":       0,
		"parentActivityIdentifier": 0,
		"subsystem":                "org.example.app",
		"category":                 "network",
		"threadID":                 4242,
		"processID":                123,
		"processImagePath":         "/usr/libexec/example-daemon",
		"processImageUUID":         "00000000-0000-0000-0000-000000000001",
		"senderImagePath":          "/usr/lib/libexample.dylib",
		"senderImageUUID":          "00000000-0000-0000-0000-000000000002",
		"senderProgramCounter":     4096,
		"bootUUID":                 "00000000-0000-0000-0000-000000000003",
		"machTimestamp":            123456789,
		"timestamp":                "2026-12-01 23:36:01.016401-0500",
		"traceID":                  1234567890123,
		"eventMessage":             "example-daemon: connection to 192.0.2.10 failed with 61",
		"backtrace": map[string]any{"frames": []any{
			map[string]any{"imageOffset": 4096, "imageUUID": "00000000-0000-0000-0000-000000000002"},
		}},
	}
}

// unifiedJSON is the invented record as one ndjson line, with the given fields replaced. A nil
// replacement removes the field.
func unifiedJSON(t testing.TB, over map[string]any) string {
	t.Helper()
	m := unifiedFields()
	for k, v := range over {
		if v == nil {
			delete(m, k)
			continue
		}
		m[k] = v
	}
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func unifiedConfig() *Config {
	cfg := defaultConfig()
	cfg.Branches = []string{"macosunified"}
	return cfg
}

func unifiedRun(t *testing.T, cfg *Config, body string) (plog.LogRecord, *harness) {
	t.Helper()
	h := newHarness(t, cfg)
	lr, _ := h.run(input{body: body, attrs: map[string]any{"log.source": "macos.unified"}})
	return lr, h
}

func unifiedHarnessWithLog(t *testing.T) (*harness, *observer.ObservedLogs) {
	t.Helper()
	core, logs := observer.New(zapcore.DebugLevel)
	reader := sdkmetric.NewManualReader()
	set := processortest.NewNopSettings(component.MustNewType(typeStr))
	set.MeterProvider = sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	set.Logger = zap.New(core)
	sink := new(consumertest.LogsSink)
	proc, err := newProcessor(set, unifiedConfig(), sink)
	if err != nil {
		t.Fatal(err)
	}
	return &harness{t: t, proc: proc, sink: sink, reader: reader}, logs
}

func TestMacosUnified_FullRecord_GivesBodyTimeAndEveryAttribute(t *testing.T) {
	lr, _ := unifiedRun(t, unifiedConfig(), unifiedJSON(t, nil))

	w4Body(t, lr, "example-daemon: connection to 192.0.2.10 failed with 61")
	w4Time(t, lr, time.Date(2026, 12, 2, 4, 36, 1, 16401000, time.UTC))
	w4Severity(t, lr, plog.SeverityNumberError, "ERROR")
	a := lr.Attributes()
	attrInt(t, a, "process.pid", 123)
	attrInt(t, a, "thread.id", 4242)
	for key, want := range map[string]string{
		"process.executable.path": "/usr/libexec/example-daemon",
		"process.executable.name": "example-daemon",
		"user.id":                 "501",
		"macos.subsystem":         "org.example.app",
		"macos.category":          "network",
		"macos.event_type":        "logEvent",
		"macos.sender.path":       "/usr/lib/libexample.dylib",
		"macos.trace_id":          "1234567890123",
		"boot.id":                 "00000000-0000-0000-0000-000000000003",
		"log.source":              "macos.unified",
	} {
		if got := attrStr(t, a, key); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
}

func TestMacosUnified_EachMessageType_GivesItsSeverity(t *testing.T) {
	for _, tt := range []struct {
		messageType string
		num         plog.SeverityNumber
		text        string
	}{
		{"Error", plog.SeverityNumberError, "ERROR"},
		{"Fault", plog.SeverityNumberFatal, "FATAL"},
		{"Default", plog.SeverityNumberInfo, "INFO"},
		{"Info", plog.SeverityNumberInfo, "INFO"},
		{"Debug", plog.SeverityNumberDebug, "DEBUG"},
		{"Unheard", plog.SeverityNumberUnspecified, ""},
	} {
		t.Run(tt.messageType, func(t *testing.T) {
			lr, _ := unifiedRun(t, unifiedConfig(), unifiedJSON(t, map[string]any{"messageType": tt.messageType}))

			w4Severity(t, lr, tt.num, tt.text)
			w4Body(t, lr, "example-daemon: connection to 192.0.2.10 failed with 61")
		})
	}
}

func TestMacosUnified_TimeStamp_KeepsItsOffsetAndAcceptsAnyFraction(t *testing.T) {
	for _, tt := range []struct {
		name, stamp string
		want        time.Time
	}{
		{"west offset", "2026-12-01 23:36:01.016401-0500", time.Date(2026, 12, 2, 4, 36, 1, 16401000, time.UTC)},
		{"east offset", "2026-12-02 05:36:01.016401+0100", time.Date(2026, 12, 2, 4, 36, 1, 16401000, time.UTC)},
		{"utc offset", "2026-12-02 04:36:01.500000+0000", time.Date(2026, 12, 2, 4, 36, 1, 500000000, time.UTC)},
		{"no fraction", "2026-12-01 23:36:01-0500", time.Date(2026, 12, 2, 4, 36, 1, 0, time.UTC)},
		{"three digits", "2026-12-01 23:36:01.123-0500", time.Date(2026, 12, 2, 4, 36, 1, 123000000, time.UTC)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			lr, _ := unifiedRun(t, unifiedConfig(), unifiedJSON(t, map[string]any{"timestamp": tt.stamp}))

			w4Time(t, lr, tt.want)
		})
	}
}

func TestMacosUnified_TimeStampThatDoesNotParse_KeepsTheRecordTimeAndShapesTheRest(t *testing.T) {
	h := newHarness(t, unifiedConfig())
	arrived := time.Date(2026, 12, 2, 5, 0, 0, 0, time.UTC)

	lr, _ := h.run(input{
		body: unifiedJSON(t, map[string]any{"timestamp": "yesterday"}), ts: arrived,
		attrs: map[string]any{"log.source": "macos.unified"},
	})

	w4Time(t, lr, arrived)
	w4Body(t, lr, "example-daemon: connection to 192.0.2.10 failed with 61")
}

func TestMacosUnified_ActivityId_IsWrittenOnlyWhenNotZero(t *testing.T) {
	zero, _ := unifiedRun(t, unifiedConfig(), unifiedJSON(t, map[string]any{"activityIdentifier": 0}))
	small, _ := unifiedRun(t, unifiedConfig(), unifiedJSON(t, map[string]any{"activityIdentifier": 1289}))
	big, _ := unifiedRun(t, unifiedConfig(), unifiedJSON(t, map[string]any{"activityIdentifier": uint64(9223372036854775809)}))

	absent(t, zero.Attributes(), "macos.activity_id")
	if got := attrStr(t, small.Attributes(), "macos.activity_id"); got != "1289" {
		t.Errorf("activity id = %q, want 1289", got)
	}
	if got := attrStr(t, big.Attributes(), "macos.activity_id"); got != "9223372036854775809" {
		t.Errorf("activity id above the signed range = %q, want it kept whole", got)
	}
}

func TestMacosUnified_DropsTheBinaryDetailAndTheRawJSON(t *testing.T) {
	lr, _ := unifiedRun(t, unifiedConfig(), unifiedJSON(t, nil))

	for _, banned := range []string{"backtrace", "imageUUID", "processImageUUID", "senderImageUUID", "senderProgramCounter", "machTimestamp", "formatString", "00000000-0000-0000-0000-000000000001", "00000000-0000-0000-0000-000000000002"} {
		if strings.Contains(lr.Body().Str(), banned) {
			t.Errorf("the body still holds %q: %q", banned, lr.Body().Str())
		}
		lr.Attributes().Range(func(k string, v pcommon.Value) bool {
			if strings.Contains(k, banned) || strings.Contains(v.AsString(), banned) {
				t.Errorf("attribute %s=%v holds %q", k, v.AsRaw(), banned)
			}
			return true
		})
	}
	absent(t, lr.Attributes(), originalKey)
	if strings.HasPrefix(lr.Body().Str(), "{") {
		t.Errorf("the body is still the JSON line: %q", lr.Body().Str())
	}
}

func TestMacosUnified_FormatString_IsTheBodyOnlyWhenTheMessageIsEmpty(t *testing.T) {
	empty, _ := unifiedRun(t, unifiedConfig(), unifiedJSON(t, map[string]any{"eventMessage": ""}))
	missing, _ := unifiedRun(t, unifiedConfig(), unifiedJSON(t, map[string]any{"eventMessage": nil}))
	both, _ := unifiedRun(t, unifiedConfig(), unifiedJSON(t, nil))

	w4Body(t, empty, "%{public}s failed with %d")
	w4Body(t, missing, "%{public}s failed with %d")
	if strings.Contains(both.Body().Str(), "%{public}") {
		t.Errorf("the format string is in the body next to the message: %q", both.Body().Str())
	}
}

func TestMacosUnified_FieldsThatAreMissing_GiveNoAttribute(t *testing.T) {
	lr, _ := unifiedRun(t, unifiedConfig(), `{"eventMessage":"bare line"}`)

	w4Body(t, lr, "bare line")
	for _, key := range []string{"process.pid", "process.executable.path", "process.executable.name", "thread.id", "user.id", "macos.subsystem", "macos.category", "macos.event_type", "macos.sender.path", "macos.activity_id", "macos.trace_id", "boot.id"} {
		absent(t, lr.Attributes(), key)
	}
	w4Severity(t, lr, plog.SeverityNumberUnspecified, "")
}

func TestMacosUnified_ExecutableName_IsTheLastPathElement(t *testing.T) {
	lr, _ := unifiedRun(t, unifiedConfig(), unifiedJSON(t, map[string]any{"processImagePath": "/Applications/Example App.app/Contents/MacOS/Example App"}))

	if got := attrStr(t, lr.Attributes(), "process.executable.name"); got != "Example App" {
		t.Errorf("process.executable.name = %q", got)
	}
}

func TestMacosUnified_InvalidJSON_LeavesTheRecordCountsItAndWarnsOnce(t *testing.T) {
	h, logs := unifiedHarnessWithLog(t)
	in := input{body: `{"eventMessage": "cut off`, attrs: map[string]any{"log.source": "macos.unified"}}

	lr, _ := h.run(in)
	h.run(in)

	w4Body(t, lr, `{"eventMessage": "cut off`)
	if got := attrStr(t, lr.Attributes(), "log.source"); got != "macos.unified" || lr.Attributes().Len() != 1 {
		t.Errorf("attributes changed: %v", lr.Attributes().AsRaw())
	}
	if got := h.counter(parseFailedMetric, "format")["macosunified"]; got != 2 {
		t.Errorf("parse_failed = %d, want 2", got)
	}
	warns := logs.FilterLevelExact(zapcore.WarnLevel).Len()
	if warns != 1 {
		t.Errorf("%d WARN lines for two bad records, want 1", warns)
	}
}

func TestMacosUnified_NoMessageAndNoFormatString_LeavesTheRecordAndCountsIt(t *testing.T) {
	line := unifiedJSON(t, map[string]any{"eventMessage": nil, "formatString": nil})
	h := newHarness(t, unifiedConfig())
	attrs := map[string]any{"log.source": "macos.unified", "log.iostream": "stdout"}

	lr, _ := h.run(input{body: line, attrs: attrs})

	w4Body(t, lr, line)
	if got := lr.Attributes().AsRaw(); !reflect.DeepEqual(got, attrs) {
		t.Errorf("attributes = %v, want them unchanged: %v", got, attrs)
	}
	if got := h.counter(parseFailedMetric, "format")["macosunified"]; got != 1 {
		t.Errorf("parse_failed = %d, want 1", got)
	}
	w4Severity(t, lr, plog.SeverityNumberUnspecified, "")
}

func TestMacosUnified_MessageAndFormatStringWithoutText_LeaveTheRecordAndCountIt(t *testing.T) {
	for name, over := range map[string]map[string]any{
		"both present and empty":          {"eventMessage": "", "formatString": ""},
		"empty message, no format string": {"eventMessage": "", "formatString": nil},
		"no message, empty format string": {"eventMessage": nil, "formatString": ""},
	} {
		t.Run(name, func(t *testing.T) {
			line := unifiedJSON(t, over)
			h := newHarness(t, unifiedConfig())
			attrs := map[string]any{"log.source": "macos.unified", "log.iostream": "stdout"}

			lr, _ := h.run(input{body: line, attrs: attrs})

			w4Body(t, lr, line)
			if got := lr.Attributes().AsRaw(); !reflect.DeepEqual(got, attrs) {
				t.Errorf("attributes = %v, want them unchanged: %v", got, attrs)
			}
			w4Severity(t, lr, plog.SeverityNumberUnspecified, "")
			if got := lr.Timestamp(); got != 0 {
				t.Errorf("timestamp = %v, want it unset", got)
			}
			if got := h.counter(parseFailedMetric, "format")["macosunified"]; got != 1 {
				t.Errorf("parse_failed = %d, want 1", got)
			}
		})
	}
}

const addrInUseMessage = "ADDRINUSE: BSD wildcard with non-wild"

// addrInUseSamples are the invented fixture records of the repeated bind error.
func addrInUseSamples(t *testing.T) []keyedSample {
	t.Helper()
	var out []keyedSample
	for _, s := range loadKeyedSamples(t)["macosunified"] {
		if strings.Contains(s.Body, "ADDRINUSE") {
			out = append(out, s)
		}
	}
	if len(out) != 3 {
		t.Fatalf("%d ADDRINUSE fixture lines, want 3", len(out))
	}
	for i, s := range out {
		if s.line != out[0].line {
			t.Fatalf("ADDRINUSE fixture line %d differs from the first", i+1)
		}
	}
	return out
}

// unifiedText reads eventMessage and formatString from the ndjson Body of a fixture record.
func unifiedText(t *testing.T, s keyedSample) (message, format string) {
	t.Helper()
	var f struct {
		EventMessage string `json:"eventMessage"`
		FormatString string `json:"formatString"`
	}
	if err := json.Unmarshal([]byte(s.Body), &f); err != nil {
		t.Fatalf("the fixture body is not JSON: %v", err)
	}
	return f.EventMessage, f.FormatString
}

func TestMacosUnified_AddrInUseFixture_BodyIsItsEventMessage(t *testing.T) {
	s := addrInUseSamples(t)[0]
	message, format := unifiedText(t, s)
	if message != addrInUseMessage || format == "" || format == message {
		t.Fatalf("fixture eventMessage = %q, formatString = %q, want the error and another format", message, format)
	}

	got := shaped(t, unifiedConfig(), s)

	if got.body != addrInUseMessage {
		t.Errorf("body = %q, want %q", got.body, addrInUseMessage)
	}
}

func TestMacosUnified_FixtureWithAnEmptyMessage_BodyIsItsFormatString(t *testing.T) {
	found := 0
	for _, s := range loadKeyedSamples(t)["macosunified"] {
		message, format := unifiedText(t, s)
		if message != "" {
			continue
		}
		found++
		if got := shaped(t, unifiedConfig(), s); format != "cache size %d" || got.body != format {
			t.Errorf("body = %q, formatString = %q, want both \"cache size %%d\"", got.body, format)
		}
	}
	if found != 1 {
		t.Errorf("%d fixtures with an empty eventMessage, want 1", found)
	}
}

// A repeated error is not folded into one record, in one batch or across batches.
func TestMacosUnified_ThreeFixtureLinesOfTheSameAddrInUseError_GiveThreeRecords(t *testing.T) {
	want := outRecord{
		body: addrInUseMessage, severity: plog.SeverityNumberError, severityText: "ERROR",
		service:  "example-listener",
		resource: map[string]any{"service.name": "example-listener"},
		attrs: map[string]any{
			"log.source":              "macos.unified",
			"process.pid":             int64(321),
			"process.executable.path": "/usr/libexec/example-listener",
			"process.executable.name": "example-listener",
			"thread.id":               int64(5150),
			"user.id":                 "0",
			"macos.subsystem":         "org.example.listener",
			"macos.category":          "socket",
			"macos.event_type":        "logEvent",
			"macos.sender.path":       "/usr/lib/libexample.dylib",
			"macos.trace_id":          "5555555555",
			"boot.id":                 "00000000-0000-0000-0000-00000000000c",
		},
	}
	for name, perBatch := range map[string]int{"one batch": 3, "a batch for each line": 1} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, unifiedConfig())
			var out []outRecord

			for batch := range slices.Chunk(addrInUseSamples(t), perBatch) {
				ld := plog.NewLogs()
				sl := ld.ResourceLogs().AppendEmpty().ScopeLogs().AppendEmpty()
				for _, s := range batch {
					lr := sl.LogRecords().AppendEmpty()
					lr.Body().SetStr(s.Body)
					if err := lr.Attributes().FromRaw(s.Attributes); err != nil {
						t.Fatal(err)
					}
				}
				out = append(out, flatten(h.runBatch(ld))...)
			}

			if len(out) != 3 {
				t.Fatalf("%d records out, 3 in", len(out))
			}
			for i, rec := range out {
				if !reflect.DeepEqual(rec, want) {
					t.Errorf("record %d = %+v, want %+v", i+1, rec, want)
				}
			}
			if got := h.counter(parseFailedMetric, "format"); len(got) != 0 {
				t.Errorf("parse_failed = %v", got)
			}
		})
	}
}

// The invented unified log samples against their expected records, attributes included.
func TestGolden_TheMacosUnifiedSamplesGiveTheExpectedRecords(t *testing.T) {
	samples := loadKeyedSamples(t)["macosunified"]
	if len(samples) == 0 {
		t.Fatal("no macosunified samples")
	}
	var records []goldenRecord
	for _, s := range samples {
		r := shaped(t, keyedOnly("macosunified"), s)
		records = append(records, goldenRecord{
			Body: r.body, Severity: int32(r.severity), SeverityText: r.severityText,
			Scope: r.scope, Resource: r.resource, Attributes: r.attrs,
		})
	}

	checkGoldenText(t, "macosunified", goldenText(t, records))
}

func TestMacosUnified_LongMessage_IsCutAtTheCapAndMarked(t *testing.T) {
	long := strings.Repeat("a", 3000)

	cut, _ := unifiedRun(t, unifiedConfig(), unifiedJSON(t, map[string]any{"eventMessage": long}))
	fits, _ := unifiedRun(t, unifiedConfig(), unifiedJSON(t, map[string]any{"eventMessage": strings.Repeat("a", 2048)}))

	if got := len(cut.Body().Str()); got != 2048 {
		t.Errorf("cut body is %d bytes, want 2048", got)
	}
	if v, ok := cut.Attributes().Get("macos.message.truncated"); !ok || !v.Bool() {
		t.Errorf("macos.message.truncated = %v, want true", v.AsRaw())
	}
	if len(fits.Body().Str()) != 2048 {
		t.Errorf("a message at the cap was cut to %d bytes", len(fits.Body().Str()))
	}
	absent(t, fits.Attributes(), "macos.message.truncated")
}

func TestMacosUnified_Cap_CutsOnACharacterBoundary(t *testing.T) {
	cfg := unifiedConfig()
	cfg.MacOSUnified.MessageMaxBytes = 5

	lr, _ := unifiedRun(t, cfg, unifiedJSON(t, map[string]any{"eventMessage": "ééé"}))

	w4Body(t, lr, "éé")
	if v, ok := lr.Attributes().Get("macos.message.truncated"); !ok || !v.Bool() {
		t.Errorf("macos.message.truncated = %v, want true", v.AsRaw())
	}
}

func TestMacosUnified_Cap_AlsoCutsTheFormatStringFallback(t *testing.T) {
	cfg := unifiedConfig()
	cfg.MacOSUnified.MessageMaxBytes = 4

	lr, _ := unifiedRun(t, cfg, unifiedJSON(t, map[string]any{"eventMessage": "", "formatString": "abcdefgh"}))

	w4Body(t, lr, "abcd")
}

func TestMacosUnified_OtherSources_AreNotTouched(t *testing.T) {
	line := unifiedJSON(t, nil)
	for name, attrs := range map[string]map[string]any{
		"other source": {"log.source": "macos.diag"},
		"no source":    {},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, unifiedConfig())

			lr, _ := h.run(input{body: line, attrs: attrs})

			w4Body(t, lr, line)
			if lr.Attributes().Len() != len(attrs) {
				t.Errorf("attributes changed: %v", lr.Attributes().AsRaw())
			}
		})
	}
}

func TestMacosUnified_SourceFromTheResource_IsClaimedToo(t *testing.T) {
	h := newHarness(t, unifiedConfig())

	lr, _ := h.run(input{body: unifiedJSON(t, nil), resource: map[string]any{"log.source": "macos.unified"}})

	w4Body(t, lr, "example-daemon: connection to 192.0.2.10 failed with 61")
}

func TestMacosUnified_Config_HasTheDefaultCapAndRejectsAValueBelowOne(t *testing.T) {
	cfg := defaultConfig()
	if cfg.MacOSUnified.MessageMaxBytes != 2048 {
		t.Errorf("default message_max_bytes = %d, want 2048", cfg.MacOSUnified.MessageMaxBytes)
	}
	cfg.MacOSUnified.MessageMaxBytes = 0

	err := cfg.Validate()

	if err == nil || !strings.Contains(err.Error(), "macosunified.message_max_bytes") {
		t.Errorf("Validate = %v, want an error that names macosunified.message_max_bytes", err)
	}
}

func TestMacosUnified_Branch_IsInTheDefaultSetAndCanBeSwitchedOff(t *testing.T) {
	on, err := newBranches(defaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	cfg := defaultConfig()
	cfg.Branches = []string{"macosdiag"}
	off, err := newBranches(cfg)
	if err != nil {
		t.Fatal(err)
	}

	has := func(bs []branch) bool {
		for _, b := range bs {
			if b.name() == "macosunified" {
				return true
			}
		}
		return false
	}
	if !has(on) || has(off) {
		t.Errorf("macosunified in the default set = %v, with other branches only = %v", has(on), has(off))
	}
}

func TestMacosUnified_Docs_NameTheBranchItsOptionAndItsMarker(t *testing.T) {
	doc := readDoc(t)

	for _, want := range []string{"**`macosunified`**", "macosunified.message_max_bytes", "macos.message.truncated", "macos.activity_id", "macos.trace_id", "process.executable.name", "boot.id"} {
		if !strings.Contains(doc, want) {
			t.Errorf("docs/log-shaping.md lacks %q", want)
		}
	}
}

func TestMacosUnified_BatchOfRecords_ShapesEachOneAlone(t *testing.T) {
	h := newHarness(t, unifiedConfig())
	ld := plog.NewLogs()
	sl := ld.ResourceLogs().AppendEmpty().ScopeLogs().AppendEmpty()
	for _, over := range []map[string]any{{"messageType": "Fault"}, {"messageType": "Debug"}} {
		lr := sl.LogRecords().AppendEmpty()
		lr.Body().SetStr(unifiedJSON(t, over))
		lr.Attributes().PutStr("log.source", "macos.unified")
	}
	bad := sl.LogRecords().AppendEmpty()
	bad.Body().SetStr("not json")
	bad.Attributes().PutStr("log.source", "macos.unified")

	if err := h.proc.ConsumeLogs(context.Background(), ld); err != nil {
		t.Fatal(err)
	}

	all := h.sink.AllLogs()
	// The unshaped record keeps the input resource, so it leaves under its own one.
	recs := plog.NewLogRecordSlice()
	for _, rl := range all[len(all)-1].ResourceLogs().All() {
		rl.ScopeLogs().At(0).LogRecords().MoveAndAppendTo(recs)
	}
	if recs.Len() != 3 {
		t.Fatalf("%d records out, want 3", recs.Len())
	}
	w4Severity(t, recs.At(0), plog.SeverityNumberFatal, "FATAL")
	w4Severity(t, recs.At(1), plog.SeverityNumberDebug, "DEBUG")
	w4Body(t, recs.At(2), "not json")
}
