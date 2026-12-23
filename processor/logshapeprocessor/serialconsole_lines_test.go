// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package logshapeprocessor

import (
	"context"
	"testing"
	"time"

	"go.opentelemetry.io/collector/pdata/plog"
)

// Every line is invented.
// cspell:ignore demod mdemo Couldn
const serialTag = `2026-12-03T10:00:00+0000 demo-node demo[7]: `

func TestSerialConsole_UntaggedLines_GetServiceAndSeverity(t *testing.T) {
	cases := map[string]struct {
		line, service, severity string
	}{
		"kernel with program":    {`[   12.000001] demod[42]: link up\r\n`, "demod", "INFO"},
		"kernel without program": {`[   12.000001] usb 1-1: new device\r\n`, "kernel", ""},
		"systemd no marker":      {`         Stopping \x1b[0;1;39mdemo.service\x1b[0m...\r\n`, "systemd", "INFO"},
		"systemd failed":         {`[FAILED] Failed to start Demo.\r\n`, "systemd", "ERROR"},
		"systemd depend":         {`[DEPEND] Dependency failed for Demo.\r\n`, "systemd", "WARN"},
		"containerd dump":        {`IO:&TaskIO{Stdin:,XXX_sizecache:0}\r\n`, "containerd", "INFO"},
		"containerd level":       {`XXX_sizecache:0} level=error\r\n`, "containerd", "ERROR"},
		"firmware":               {`PciBus: Discovered PCI @ [00|01|00]\r\n`, "firmware", ""},
		"firmware hex select":    {`Select Item: 0x26\r\n`, "firmware", "INFO"},
		"firmware hash alg":      {`ReadPcr - HashAlg = 0x0004, Pcr[08], digest = 54 49 BD D4 ...\r\n`, "firmware", "INFO"},
		"firmware no protocol":   {`None of Tcg2Protocol/CcMeasurementProtocol is installed.\r\n`, "firmware", "INFO"},
		"unknown":                {`Demo.Value: 1\r\n`, "", ""},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			lr, res := runW4(t, serialEscaped(c.line))

			got := attrText(res.Attributes(), "service.name")
			if got != c.service || lr.SeverityText() != c.severity {
				t.Fatalf("service = %q severity = %q", got, lr.SeverityText())
			}
		})
	}
}

func TestSerialConsole_UnparsedLines_KeepTheBodyAfterCleanup(t *testing.T) {
	cases := map[string]struct {
		line, body string
	}{
		"wrapped name tail":   {`ca.crt\"/\"demo-object\" not registered\r\n`, `ca.crt"/"demo-object" not registered`},
		"wrapped object tail": {`(UID: \"demo-uid\") : object \"demo-ns\"/\"demo\" not registered\r\n`, `(UID: "demo-uid") : object "demo-ns"/"demo" not registered`},
		"counter":             {`Demo.Value: 1\r\n`, `Demo.Value: 1`},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			lr, res := runW4(t, serialEscaped(c.line))

			w4Body(t, lr, c.body)
			w4Severity(t, lr, plog.SeverityNumberUnspecified, "")
			if got := attrText(res.Attributes(), "service.name"); got != "" {
				t.Fatalf("service.name = %q, want unset", got)
			}
		})
	}
}

func TestSerialConsole_KernelProgram_SetsThePid(t *testing.T) {
	lr, _ := runW4(t, serialEscaped(`[   12.000001] demod[42]: link up\r\n`))

	attrInt(t, lr.Attributes(), "process.pid", 42)
}

func TestSerialConsole_DateAndLevelWord_SetsTheSeverity(t *testing.T) {
	lr, _ := runW4(t, serialEscaped(serialTag+`2026-12-03 10:00:00 WARNING  disk slow\r\n`))

	w4Severity(t, lr, plog.SeverityNumberWarn, "WARN")
}

func TestSerialConsole_SerialportLogProto_IsInfo(t *testing.T) {
	lr, res := runW4(t, serialEscaped(serialTag+`[cloud.kubernetes.monitoring.proto.SerialportLog] {\"status\":\"ok\"}\r\n`))

	w4Severity(t, lr, plog.SeverityNumberInfo, "INFO")
	if got := attrStr(t, res.Attributes(), "service.name"); got != "serialportlog" {
		t.Fatalf("service.name = %q", got)
	}
	w4Body(t, lr, `[cloud.kubernetes.monitoring.proto.SerialportLog] {"status":"ok"}`)
}

func TestSerialConsole_UnterminatedMsg_KeepsTheRestOfTheLine(t *testing.T) {
	lr, _ := runW4(t, serialEscaped(serialTag+`level=info msg=\"Received event: {ID:demo\r\n`))

	w4Body(t, lr, "Received event: {ID:demo")
}

func TestSerialConsole_LeftoverEscapedQuotes_AreRemoved(t *testing.T) {
	lr, _ := runW4(t, serialEscaped(`Couldn\\'t read \\\"demo\\\"\r\n`))

	w4Body(t, lr, `Couldn't read "demo"`)
}

func TestSerialConsole_KlogWithNestedQuotes_KeepsTheWholeMessage(t *testing.T) {
	line := serialTag + `I1203 10:00:00.000001 7 a.go:1] \"Mounted \\\"demo-vol\\\" ok\" pod=\"ns/demo\"\r\n`
	in := serialEscaped(line)
	in.ts = time.Date(2026, 12, 3, 10, 0, 1, 0, time.UTC)

	lr, _ := runW4(t, in)

	w4Body(t, lr, `Mounted "demo-vol" ok`)
}

func TestSerialConsole_ServiceAndSeverityAlreadySet_AreKept(t *testing.T) {
	in := serialEscaped(serialTag + `level=error msg=\"x\"\r\n`)
	in.resource = map[string]any{"service.name": "set-before"}
	in.severity = plog.SeverityNumberDebug

	lr, res := runW4(t, in)

	if got := attrStr(t, res.Attributes(), "service.name"); got != "set-before" || lr.SeverityNumber() != plog.SeverityNumberDebug {
		t.Fatalf("service = %q severity = %v", got, lr.SeverityNumber())
	}
}

func TestSerialConsole_CursorCodeOnly_IsDropped(t *testing.T) {
	h := newHarness(t, defaultConfig())
	if err := h.proc.ConsumeLogs(context.Background(), serialEscaped(`\x1bM\r\n`).logs()); err != nil {
		t.Fatal(err)
	}

	if n := h.sink.LogRecordCount(); n != 0 {
		t.Fatalf("records = %d", n)
	}
}

func TestSerialConsole_UntaggedDateAndLevel_SetsTheSeverity(t *testing.T) {
	lr, _ := runW4(t, serialEscaped(`2026-12-03 10:00:00 ERROR disk gone\r\n`))

	w4Severity(t, lr, plog.SeverityNumberError, "ERROR")
}

func TestSerialConsole_TaggedStructDumpWithNoLevel_IsInfo(t *testing.T) {
	lr, _ := runW4(t, serialEscaped(serialTag+`IO:&TaskIO{Stdin:,XXX_sizecache:0}\r\n`))

	w4Severity(t, lr, plog.SeverityNumberInfo, "INFO")
}

func TestSerialConsole_KernelWithNoProgram_SetsNoPid(t *testing.T) {
	lr, _ := runW4(t, serialEscaped(`[   12.000001] usb 1-1: new device\r\n`))

	absent(t, lr.Attributes(), "process.pid")
}

func TestSerialConsole_ProgressLines_AreSystemd(t *testing.T) {
	cases := map[string]string{
		`[  OK  ] Started Demo.\r\n`:                       "INFO",
		`[ ***  ] (1 of 2) Job demo running (1s / 9s)\r\n`: "WARN",
		`         Mounting /demo...\r\n`:                   "INFO",
		`[  OK  ] Reached target Demo.\r\n`:                "INFO",
	}
	for line, severity := range cases {
		lr, res := runW4(t, serialEscaped(line))

		if got := attrText(res.Attributes(), "service.name"); got != "systemd" || lr.SeverityText() != severity {
			t.Errorf("%s: service = %q severity = %q", line, got, lr.SeverityText())
		}
	}
}

func TestSerialConsole_CursorCodeWithOtherText_IsKept(t *testing.T) {
	h := newHarness(t, defaultConfig())
	if err := h.proc.ConsumeLogs(context.Background(), serialEscaped(`\x1bM demo\r\n`).logs()); err != nil {
		t.Fatal(err)
	}

	if n := h.sink.LogRecordCount(); n != 1 {
		t.Fatalf("records = %d", n)
	}
}

func TestSerialConsole_EverySerialRule_KeepsServiceAndSeverity(t *testing.T) {
	lines := []string{
		`[   12.000001] demod[42]: link up\r\n`,
		`[FAILED] Failed to start Demo.\r\n`,
		`XXX_sizecache:0} level=error\r\n`,
		`PciBus: Discovered PCI @ [00|01|00]\r\n`,
		`[cloud.kubernetes.monitoring.proto.SerialportLog] {}\r\n`,
		serialTag + `[cloud.kubernetes.monitoring.proto.SerialportLog] {}\r\n`,
		serialTag + `2026-12-03 10:00:00 ERROR disk gone\r\n`,
		serialTag + `IO:&TaskIO{XXX_sizecache:0}\r\n`,
		serialTag + `E1203 10:00:00.000001 7 a.go:1] \"x\"\r\n`,
	}
	for _, line := range lines {
		in := serialEscaped(line)
		in.ts = time.Date(2026, 12, 3, 10, 0, 1, 0, time.UTC)
		in.resource = map[string]any{"service.name": "set-before"}
		in.severity = plog.SeverityNumberDebug

		lr, res := runW4(t, in)

		if got := attrText(res.Attributes(), "service.name"); got != "set-before" || lr.SeverityNumber() != plog.SeverityNumberDebug {
			t.Errorf("%s: service = %q severity = %v", line, got, lr.SeverityNumber())
		}
	}
}

func TestSerialConsole_EachProgressMarkerAndVerb_IsSystemd(t *testing.T) {
	cases := map[string]string{
		`[  OK  ] demo.service`:               "INFO",
		`[FAILED] demo.service`:               "ERROR",
		`[DEPEND] demo.service`:               "WARN",
		`[ ***  ] Job demo running (1s / 9s)`: "WARN",
		`[  *** ] Job demo waiting`:           "INFO",
		`Starting demo.service...`:            "INFO",
		`Stopping demo.service...`:            "INFO",
		`Mounting /demo...`:                   "INFO",
		`Unmounting /demo...`:                 "INFO",
		`Started demo.service.`:               "INFO",
		`Stopped demo.service.`:               "INFO",
		`Mounted /demo.`:                      "INFO",
		`Unmounted /demo.`:                    "INFO",
		`Reached target Demo.`:                "INFO",
		`Finished demo.service.`:              "INFO",
	}
	for line, severity := range cases {
		t.Run(line, func(t *testing.T) {
			lr, res := runW4(t, serialEscaped(line+`\r\n`))

			if got := attrText(res.Attributes(), "service.name"); got != "systemd" || lr.SeverityText() != severity {
				t.Fatalf("service = %q severity = %q", got, lr.SeverityText())
			}
		})
	}
}

func TestSerialConsole_UnmarkedOtherLeadingWord_IsNotSystemd(t *testing.T) {
	lr, res := runW4(t, serialEscaped(`Rebooting demo.service...\r\n`))

	w4Severity(t, lr, plog.SeverityNumberUnspecified, "")
	if got := attrText(res.Attributes(), "service.name"); got != "" {
		t.Fatalf("service.name = %q, want unset", got)
	}
}
