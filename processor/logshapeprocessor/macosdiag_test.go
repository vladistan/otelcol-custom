// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// cspell:ignore macos macosdiag
package logshapeprocessor

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
)

// Every report text below is INVENTED: it follows the layout of a macOS crash report, with made-up
// names, ids, addresses and times. No text of a real report is used.

const macosDiagIPS = `{"app_name":"ExampleApp","timestamp":"2026-11-30 10:15:02.00 -0500","app_version":"1.0","bug_type":"309","os_version":"macOS 14.5 (23F79)","incident_id":"00000000-0000-0000-0000-000000000001","name":"ExampleApp"}
{
  "procName" : "ExampleApp",
  "exception" : {"codes":"0x0000000000000001, 0x0000000000000000","type":"EXC_BAD_ACCESS","signal":"SIGSEGV","subtype":"KERN_INVALID_ADDRESS at 0x0000000000000000"},
  "termination" : {"namespace":"SIGNAL","indicator":"Segmentation fault: 11"}
}
`

const macosDiagCrash = `Process:               ExampleApp [1234]
Path:                  /Applications/ExampleApp.app/Contents/MacOS/ExampleApp
Identifier:            org.example.app
Version:               1.0 (1)

Date/Time:             2026-11-30 10:15:02.123 -0500
OS Version:            macOS 14.5 (23F79)

Exception Type:        EXC_BAD_ACCESS (SIGSEGV)
Exception Codes:       KERN_INVALID_ADDRESS at 0x0000000000000000
`

const macosDiagDiag = `Date/Time:        2026-11-30 10:20:00.000 -0500
End time:         2026-11-30 10:21:40.000 -0500
OS Version:       macOS 14.5 (Build 23F79)
Architecture:     x86_64
Report Version:   40

Event:            cpu usage
Action taken:     none
Command:          ExampleApp
Path:             /Applications/ExampleApp.app/Contents/MacOS/ExampleApp
`

const macosDiagPanic = `panic(cpu 0 caller 0xffffff8000000000): "Example kernel trap at 0x0000000000000000, type 14=page fault"@/example/trap.c:1
Panicked task 0xffffff8000000001: 0 pages, 0 threads: pid 0: kernel_task
OS version: 23F79
Kernel version: Darwin Kernel Version 23.5.0
Time Since Boot: 1234s
Date/Time: 2026-11-30 10:25:00.000 -0500
`

func macosDiagRun(t *testing.T, name, text string) plog.LogRecord {
	t.Helper()
	cfg := defaultConfig()
	cfg.Branches = []string{"macosdiag"}
	h := newHarness(t, cfg)
	lr, _ := h.run(input{body: text, attrs: map[string]any{"log.source": "macos.diag", "log.file.name": name}})
	return lr
}

func TestMacosDiag_EachReportKind_GivesAShortSummaryBody(t *testing.T) {
	for _, tt := range []struct{ name, file, text, body string }{
		{"ips", "ExampleApp-2026-11-30-101502.ips", macosDiagIPS,
			"ExampleApp bug_type 309, macOS 14.5 (23F79), 2026-11-30 10:15:02.00 -0500: EXC_BAD_ACCESS (SIGSEGV)"},
		{"crash", "ExampleApp_2026-11-30-101502.crash", macosDiagCrash,
			"ExampleApp crash, macOS 14.5 (23F79), 2026-11-30 10:15:02.123 -0500: EXC_BAD_ACCESS (SIGSEGV)"},
		{"diag", "ExampleApp_2026-11-30-102000_host.diag", macosDiagDiag,
			"ExampleApp diag, macOS 14.5 (Build 23F79), 2026-11-30 10:20:00.000 -0500: cpu usage"},
		{"panic", "Kernel-2026-11-30-102500.panic", macosDiagPanic,
			`kernel panic, OS 23F79, 2026-11-30 10:25:00.000 -0500: Example kernel trap at 0x0000000000000000, type 14=page fault`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			lr := macosDiagRun(t, tt.file, tt.text)

			w4Body(t, lr, tt.body)
			if got := attrStr(t, lr.Attributes(), "macos.report.kind"); got != tt.name {
				t.Errorf("macos.report.kind = %q", got)
			}
		})
	}
}

func TestMacosDiag_IPS_GivesProcessBugTypeAndOSAttributes(t *testing.T) {
	lr := macosDiagRun(t, "x.ips", macosDiagIPS)

	a := lr.Attributes()
	for key, want := range map[string]string{
		"process.executable.name": "ExampleApp",
		"macos.report.bug_type":   "309",
		"os.description":          "macOS 14.5 (23F79)",
	} {
		if got := attrStr(t, a, key); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
}

func TestMacosDiag_ReportTime_BecomesTheRecordTimestamp(t *testing.T) {
	lr := macosDiagRun(t, "x.ips", macosDiagIPS)

	want := time.Date(2026, 11, 30, 15, 15, 2, 0, time.UTC)
	if got := lr.Timestamp().AsTime(); !got.Equal(want) {
		t.Fatalf("timestamp = %v, want %v", got, want)
	}
}

func TestMacosDiag_Severity_ErrorForACrashAndPanicWarnForADiag(t *testing.T) {
	for _, tt := range []struct {
		file, text, word string
		num              plog.SeverityNumber
	}{
		{"x.ips", macosDiagIPS, "ERROR", plog.SeverityNumberError},
		{"x.crash", macosDiagCrash, "ERROR", plog.SeverityNumberError},
		{"x.panic", macosDiagPanic, "ERROR", plog.SeverityNumberError},
		{"x.diag", macosDiagDiag, "WARN", plog.SeverityNumberWarn},
	} {
		t.Run(tt.file, func(t *testing.T) {
			w4Severity(t, macosDiagRun(t, tt.file, tt.text), tt.num, tt.word)
		})
	}
}

func TestMacosDiag_IPSWithAHeaderAndNoValidBody_StillGivesTheHeaderSummary(t *testing.T) {
	text := strings.SplitN(macosDiagIPS, "\n", 2)[0] + "\n{ \"procName\" : \"Exam"

	lr := macosDiagRun(t, "x.ips", text)

	w4Body(t, lr, "ExampleApp bug_type 309, macOS 14.5 (23F79), 2026-11-30 10:15:02.00 -0500")
	if got := attrStr(t, lr.Attributes(), originalKey); got != text {
		t.Errorf("%s = %q", originalKey, got)
	}
}

func TestMacosDiag_FullText_IsKeptUnderTheByteCap(t *testing.T) {
	cfg := defaultConfig()
	cfg.Branches = []string{"macosdiag"}
	cfg.MacOSDiag.OriginalMaxBytes = 64
	h := newHarness(t, cfg)

	lr, _ := h.run(input{body: macosDiagCrash, attrs: map[string]any{"log.source": "macos.diag", "log.file.name": "x.crash"}})

	got := attrStr(t, lr.Attributes(), originalKey)
	if len(got) != 64 || !strings.HasPrefix(macosDiagCrash, got) {
		t.Fatalf("original = %d bytes %q", len(got), got)
	}
	if v, ok := lr.Attributes().Get(originalKey + ".truncated"); !ok || !v.Bool() {
		t.Errorf("truncated = %v", lr.Attributes().AsRaw())
	}
}

func TestMacosDiag_ARecordOfAnotherSource_IsNotClaimed(t *testing.T) {
	cfg := defaultConfig()
	cfg.Branches = []string{"macosdiag"}
	h := newHarness(t, cfg)

	lr, _ := h.run(input{body: macosDiagCrash, attrs: map[string]any{"log.source": "file"}})

	w4Untouched(t, lr, macosDiagCrash, map[string]any{"log.source": "file"})
}

func TestMacosDiag_TextOfNoKnownLayout_IsKeptAsItIs(t *testing.T) {
	cfg := defaultConfig()
	cfg.Branches = []string{"macosdiag"}
	h := newHarness(t, cfg)
	const text = "something else entirely"
	attrs := map[string]any{"log.source": "macos.diag", "log.file.name": "x.crash"}

	lr, _ := h.run(input{body: text, attrs: attrs})

	w4Untouched(t, lr, text, attrs)
}

// The panic reports below are invented from the shape of a real report: a JSON header line, then a
// JSON body with a multi-line macOSPanicString.
const macosPanicHeader = `{"bug_type":"210","os_version":"Bridge OS 9.9 (00A0000)","timestamp":"2026-12-02 13:26:29.00 -0500","incident_id":"00000000-0000-0000-0000-000000000002"}`

// macosPanicRun shapes an .ips report whose body holds the given panic string.
func macosPanicRun(t *testing.T, mutate func(*Config), panicString string) plog.LogRecord {
	t.Helper()
	body, err := json.Marshal(map[string]any{"bug_type": "210", "macOSPanicString": panicString})
	if err != nil {
		t.Fatal(err)
	}
	return macosPanicRunText(t, mutate, macosPanicHeader+"\n"+string(body))
}

func macosPanicRunText(t *testing.T, mutate func(*Config), text string) plog.LogRecord {
	t.Helper()
	cfg := defaultConfig()
	cfg.Branches = []string{"macosdiag"}
	if mutate != nil {
		mutate(cfg)
	}
	h := newHarness(t, cfg)
	lr, _ := h.run(input{body: text, attrs: map[string]any{"log.source": "macos.diag", "log.file.name": "panic-full-example.ips"}})
	return lr
}

func TestMacosDiag_PanicString_GivesSummaryCPUAndKind(t *testing.T) {
	cases := []struct {
		name, panicString, summary, kind string
		cpu                              int64 // -1 when the attribute is absent
	}{
		{"three lines, first only", "Panic(CPU 0, time 111): something odd happened\nregister dump line\nbacktrace line", "Panic(CPU 0, time 111): something odd happened", "", 0},
		{"nmipi on cpu 7", "Panic(CPU 7, time 222): NMIPI for unresponsive processor: TLB flush timeout, TLB state:0x0\nx0: 0x0", "Panic(CPU 7, time 222): NMIPI for unresponsive processor: TLB flush timeout, TLB state:0x0", "nmipi_tlb_flush_timeout", 7},
		{"watchdog", "Panic(CPU 2, time 333): Watchdog Timeout: no checkins from example", "Panic(CPU 2, time 333): Watchdog Timeout: no checkins from example", "watchdog_timeout", 2},
		{"kernel trap", "Panic(CPU 1, time 444): Kernel trap at 0x0000000000000000, type 14", "Panic(CPU 1, time 444): Kernel trap at 0x0000000000000000, type 14", "kernel_trap", 1},
		{"no cpu", "Panic: NMIPI for unresponsive processor: TLB flush timeout", "Panic: NMIPI for unresponsive processor: TLB flush timeout", "nmipi_tlb_flush_timeout", -1},
		{"unknown kind", "Panic(CPU 3, time 555): an unlisted failure", "Panic(CPU 3, time 555): an unlisted failure", "", 3},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			lr := macosPanicRun(t, nil, tc.panicString)
			a := lr.Attributes()
			if got := attrStr(t, a, "macos.panic.summary"); got != tc.summary {
				t.Errorf("summary = %q, want %q", got, tc.summary)
			}
			kind, hasKind := a.Get("macos.panic.kind")
			switch {
			case tc.kind == "" && hasKind:
				t.Errorf("kind = %q, want none", kind.Str())
			case tc.kind != "" && (!hasKind || kind.Str() != tc.kind):
				t.Errorf("kind = %v (present %v), want %q", kind.AsRaw(), hasKind, tc.kind)
			}
			v, ok := a.Get("macos.panic.cpu")
			if tc.cpu < 0 && ok {
				t.Errorf("cpu = %v, want none", v.AsRaw())
			}
			if tc.cpu >= 0 && (!ok || v.Int() != tc.cpu) {
				t.Errorf("cpu = %v (present %v), want %d", v.AsRaw(), ok, tc.cpu)
			}
			if got := attrStr(t, a, "log.source"); got != "macos.diag" {
				t.Errorf("log.source = %q", got)
			}
		})
	}
}

func TestMacosDiag_PanicSummary_IsCutAtTheCapOnARuneBoundary(t *testing.T) {
	long := strings.Repeat("a", 300)
	// 255 ASCII bytes then a 2-byte rune: byte 256 is inside the rune.
	multi := strings.Repeat("a", 255) + "é" + strings.Repeat("b", 10)
	exact := strings.Repeat("a", 256)
	cases := []struct {
		name, first string
		max         int
		want        string
	}{
		{"default cap", long, 0, long[:256]},
		{"rune not split", multi, 0, multi[:255]},
		{"custom cap", "Panic(CPU 0, time 1): abcdef", 12, "Panic(CPU 0,"},
		{"short line kept", "short", 0, "short"},
		{"exactly the cap", exact, 0, exact},
		{"one over the cap", exact + "b", 0, exact},
		{"3-byte rune straddles the cap", strings.Repeat("a", 254) + "€" + "tail", 0, strings.Repeat("a", 254)},
		{"4-byte rune straddles the cap", strings.Repeat("a", 254) + "😀" + "tail", 0, strings.Repeat("a", 254)},
		{"3-byte rune ends at the cap", strings.Repeat("a", 253) + "€" + "tail", 0, strings.Repeat("a", 253) + "€"},
		{"leading BOM is dropped", "\ufeffPanic(CPU 4, time 1): x", 0, "Panic(CPU 4, time 1): x"},
		{"spaces around the line are trimmed", "  \tPanic(CPU 4, time 1): x  ", 0, "Panic(CPU 4, time 1): x"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mutate := func(c *Config) {
				if tc.max > 0 {
					c.MacOSDiag.PanicSummaryMaxBytes = tc.max
				}
			}
			lr := macosPanicRun(t, mutate, tc.first+"\nsecond line")
			if got := attrStr(t, lr.Attributes(), "macos.panic.summary"); got != tc.want {
				t.Errorf("summary = %d bytes %q, want %d bytes", len(got), got, len(tc.want))
			}
		})
	}
}

func TestMacosDiag_BridgePanicWithoutAUsablePanicString_IsLeftAsItWasAndCounted(t *testing.T) {
	cases := map[string]string{
		"body not json":          macosPanicHeader + "\n{ \"macOSPanicString\" : \"Pan",
		"no panic string":        macosPanicHeader + "\n{\"bug_type\":\"210\"}",
		"empty":                  macosPanicHeader + "\n{\"macOSPanicString\":\"\"}",
		"not a string":           macosPanicHeader + "\n{\"macOSPanicString\":7}",
		"blank first line":       macosPanicHeader + "\n{\"macOSPanicString\":\"\\nrest\"}",
		"spaces only first line": macosPanicHeader + "\n{\"macOSPanicString\":\" \\t \\nrest\"}",
		"BOM only first line":    macosPanicHeader + "\n{\"macOSPanicString\":\"\\ufeff\\nrest\"}",
	}
	attrs := map[string]any{"log.source": "macos.diag", "log.file.name": "panic-full-example.ips"}
	for name, text := range cases {
		t.Run(name, func(t *testing.T) {
			cfg := defaultConfig()
			cfg.Branches = []string{"macosdiag"}
			h := newHarness(t, cfg)

			lr, _ := h.run(input{body: text, attrs: attrs})

			w4Untouched(t, lr, text, attrs)
			w4Failed(t, h, "macosdiag")
		})
	}
}

func TestMacosDiag_OrdinaryIPSWithoutAPanicString_IsShapedAndNotCounted(t *testing.T) {
	cfg := defaultConfig()
	cfg.Branches = []string{"macosdiag"}
	h := newHarness(t, cfg)

	lr, _ := h.run(input{body: macosDiagIPS, attrs: map[string]any{"log.source": "macos.diag", "log.file.name": "x.ips"}})

	w4Body(t, lr, "ExampleApp bug_type 309, macOS 14.5 (23F79), 2026-11-30 10:15:02.00 -0500: EXC_BAD_ACCESS (SIGSEGV)")
	if got := h.counter(parseFailedMetric, "format"); len(got) != 0 {
		t.Errorf("parse_failed = %v, want none", got)
	}
}

func TestMacosDiag_ReportWithoutAPanicString_IsUnchanged(t *testing.T) {
	for name, text := range map[string]string{"x.ips": macosDiagIPS, "x.crash": macosDiagCrash, "x.diag": macosDiagDiag, "x.panic": macosDiagPanic} {
		lr := macosDiagRun(t, name, text)
		for k := range lr.Attributes().AsRaw() {
			if strings.HasPrefix(k, "macos.panic.") {
				t.Errorf("%s: unexpected attribute %s", name, k)
			}
		}
	}
	lr := macosDiagRun(t, "x.ips", macosDiagIPS)
	w4Body(t, lr, "ExampleApp bug_type 309, macOS 14.5 (23F79), 2026-11-30 10:15:02.00 -0500: EXC_BAD_ACCESS (SIGSEGV)")
	if got := len(lr.Attributes().AsRaw()); got != 7 {
		t.Errorf("attribute count = %d, want 7: %v", got, lr.Attributes().AsRaw())
	}
}

func TestMacosDiag_PanicSummaryMaxBytes_DefaultsTo256AndMustBePositive(t *testing.T) {
	cfg := defaultConfig()
	if cfg.MacOSDiag.PanicSummaryMaxBytes != 256 {
		t.Errorf("default panic_summary_max_bytes = %d, want 256", cfg.MacOSDiag.PanicSummaryMaxBytes)
	}
	cfg.MacOSDiag.PanicSummaryMaxBytes = 0
	err := cfg.Validate()
	if err == nil || !strings.Contains(err.Error(), "macosdiag.panic_summary_max_bytes") {
		t.Errorf("Validate = %v, want an error that names macosdiag.panic_summary_max_bytes", err)
	}
}

func TestMacosDiag_OnlyTheExactBridgeOSHeaderMakesAPanicReportRequired(t *testing.T) {
	cases := map[string]bool{
		"Bridge OS 11.0 (00A0000)": true,
		"bridgeOS 9":               false,
		"BridgeOS 9":               false,
		"bridge os 9":              false,
		"macOS 14.5 (23F79)":       false,
	}
	for osVersion, counted := range cases {
		t.Run(osVersion, func(t *testing.T) {
			text := `{"bug_type":"210","os_version":"` + osVersion + `","timestamp":"2026-12-02 13:26:29.00 -0500"}` + "\n" + `{"bug_type":"210"}`
			cfg := defaultConfig()
			cfg.Branches = []string{"macosdiag"}
			h := newHarness(t, cfg)

			lr, _ := h.run(input{body: text, attrs: map[string]any{"log.source": "macos.diag", "log.file.name": "x.ips"}})

			failed := h.counter(parseFailedMetric, "format")["macosdiag"] == 1
			if failed != counted {
				t.Errorf("counted = %v, want %v (body %q)", failed, counted, lr.Body().Str())
			}
		})
	}
}

func TestMacosDiag_OrdinaryIPSWithAPanicString_GetsThePanicAttributesAndIsNotCounted(t *testing.T) {
	body, err := json.Marshal(map[string]any{"macOSPanicString": "Panic(CPU 5, time 9): Kernel trap at 0x0, type 14\nrest"})
	if err != nil {
		t.Fatal(err)
	}
	header := `{"bug_type":"210","os_version":"macOS 14.5 (23F79)","timestamp":"2026-12-02 13:26:29.00 -0500"}`
	cfg := defaultConfig()
	cfg.Branches = []string{"macosdiag"}
	h := newHarness(t, cfg)

	lr, _ := h.run(input{body: header + "\n" + string(body), attrs: map[string]any{"log.source": "macos.diag", "log.file.name": "x.ips"}})

	a := lr.Attributes()
	if got := attrStr(t, a, "macos.panic.kind"); got != "kernel_trap" {
		t.Errorf("kind = %q", got)
	}
	if v, ok := a.Get("macos.panic.cpu"); !ok || v.Int() != 5 {
		t.Errorf("cpu = %v", a.AsRaw())
	}
	if got := h.counter(parseFailedMetric, "format"); len(got) != 0 {
		t.Errorf("parse_failed = %v, want none", got)
	}
}

func TestMacosDiag_WrongTypedPanicStringOnAnOrdinaryReport_KeepsTheExceptionDetail(t *testing.T) {
	text := macosDiagHeader() + "\n" + `{"macOSPanicString":7,"exception":{"type":"EXC_BAD_ACCESS","signal":"SIGSEGV"}}`

	lr := macosDiagRun(t, "x.ips", text)

	w4Body(t, lr, "ExampleApp bug_type 309, macOS 14.5 (23F79), 2026-11-30 10:15:02.00 -0500: EXC_BAD_ACCESS (SIGSEGV)")
	if _, ok := lr.Attributes().Get("macos.panic.summary"); ok {
		t.Error("macos.panic.summary set for a numeric macOSPanicString")
	}
}

func macosDiagHeader() string { return strings.SplitN(macosDiagIPS, "\n", 2)[0] }

func TestMacosDiag_Docs_NameEveryPanicAttribute(t *testing.T) {
	lr := macosPanicRun(t, nil, "Panic(CPU 7, time 222): NMIPI for unresponsive processor: TLB flush timeout")
	var names []string
	lr.Attributes().Range(func(k string, _ pcommon.Value) bool {
		if strings.HasPrefix(k, "macos.panic.") {
			names = append(names, k)
		}
		return true
	})
	if len(names) != 3 {
		t.Fatalf("panic attributes = %v, want summary, cpu and kind", names)
	}

	edge, err := os.ReadFile(filepath.Join("..", "..", "docs", "macos-edge.md"))
	if err != nil {
		t.Fatal(err)
	}
	for file, doc := range map[string]string{"docs/log-shaping.md": readDoc(t), "docs/macos-edge.md": string(edge)} {
		for _, name := range names {
			if !strings.Contains(doc, "`"+name+"`") {
				t.Errorf("%s does not name %s", file, name)
			}
		}
	}
}
