// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package logshapeprocessor

import (
	"strings"
	"testing"

	"go.opentelemetry.io/collector/pdata/plog"
)

// Every line below is invented.
// cspell:ignore demod smpboot
func shapeSerial(t *testing.T, in input) (plog.LogRecord, string) {
	t.Helper()
	lr, res := runW4(t, in)
	return lr, attrText(res.Attributes(), "service.name")
}

func TestSerialVerbs_EachProgressVerbGivesSystemdAndInfo(t *testing.T) {
	for _, line := range []string{
		`Activating swap /demo/swapfile...\r\n`,
		`Deactivating swap /demo/swapfile...\r\n`,
		`Listening on D-Bus System Message Bus Socket.\r\n`,
		`Reloading demo.service...\r\n`,
		`Reloaded demo.service.\r\n`,
		`Created slice system-demo.slice.\r\n`,
		`Stopped target Demo Target.\r\n`,
		`Starting demo.service...\r\n`,
		`Started containerd container runtime.\r\n`,
	} {
		lr, svc := shapeSerial(t, serialEscaped(line))

		if svc != "systemd" || lr.SeverityText() != "INFO" {
			t.Errorf("%s: service=%q severity=%q, want systemd INFO", line, svc, lr.SeverityText())
		}
	}
}

func TestSerialVerbs_ALeadingVerbOfPlainTextGetsNoService(t *testing.T) {
	for _, line := range []string{
		`Starting point of text\r\n`,
		`Activating the plan soon\r\n`,
		`Listening on the wire\r\n`,
		`Reloaded values were stale\r\n`,
		`Created slice of text\r\n`,
		`Stopped target practice\r\n`,
	} {
		lr, svc := shapeSerial(t, serialEscaped(line))

		if svc != "" || lr.SeverityText() != "" {
			t.Errorf("%s: service=%q severity=%q, want none", line, svc, lr.SeverityText())
		}
	}
}

func TestSerialKernel_AnAllowListedLineGetsInfoAndKeepsItsService(t *testing.T) {
	for line, service := range map[string]string{
		`[   12.000001] smpboot: CPU 3 is now offline\r\n`:                    "kernel",
		`[   12.000002] CPU3 is now online\r\n`:                               "kernel",
		`[   12.000003] e1000: eth0 NIC Link is Up 1000 Mbps\r\n`:             "kernel",
		`[   12.000004] demod[42]: eth0: link becomes ready\r\n`:              "demod",
		`[   12.000005] demod[42]: eth0: carrier acquired\r\n`:                "demod",
		`[   12.000006] demod[42]: eth0: carrier lost\r\n`:                    "demod",
		`[   12.000007] r8169 0000:01:00.0 eth0: Link is Up - 1Gbps/Full\r\n`: "kernel",
	} {
		lr, svc := shapeSerial(t, serialEscaped(line))

		if svc != service || lr.SeverityText() != "INFO" {
			t.Errorf("%s: service=%q severity=%q, want %s INFO", line, svc, lr.SeverityText(), service)
		}
	}
}

func TestSerialKernel_ALineOutsideTheListsKeepsItsSeverity(t *testing.T) {
	lr, svc := shapeSerial(t, serialEscaped(`[   12.000001] usb 1-1: new device\r\n`))

	if svc != "kernel" || lr.SeverityText() != "" {
		t.Errorf("service=%q severity=%q, want kernel with none", svc, lr.SeverityText())
	}
}

// The image retag program writes its progress to the kernel log: the tag line, the bare digest and a
// containerd deprecation warning. All three are normal progress and keep the program as the service.
func TestSerialKernel_ALineOfTheRetagProgramGetsInfoAndItsOwnService(t *testing.T) {
	digest := "sha256:" + strings.Repeat("ab", 32)
	for _, line := range []string{
		`[   12.000001] retag-preloaded-images.sh[321]: Tagging image registry.example.test/demo/app@` + digest + ` to registry.example.test/demo/app:v1\r\n`,
		`[   12.000002] retag-preloaded-images.sh[321]: ` + digest + `\r\n`,
		`[   12.000003] retag-preloaded-images.sh[321]: time=2026-01-01T00:00:00Z level=warning msg=deprecated\r\n`,
	} {
		lr, svc := shapeSerial(t, serialEscaped(line))

		if svc != "retag-preloaded-images.sh" || lr.SeverityText() != "INFO" {
			t.Errorf("%s: service=%q severity=%q, want retag-preloaded-images.sh INFO", line, svc, lr.SeverityText())
		}
	}
}

func TestSerialKernel_ALineOfAnotherProgramWithTheSameTextKeepsItsSeverity(t *testing.T) {
	lr, svc := shapeSerial(t, serialEscaped(`[   12.000001] other-tool.sh[322]: Tagging image registry.example.test/demo/app to registry.example.test/demo/app:v1\r\n`))

	if svc != "other-tool.sh" || lr.SeverityText() != "" {
		t.Errorf("service=%q severity=%q, want other-tool.sh with none", svc, lr.SeverityText())
	}
}

func TestSerialKernel_ASeverityThatIsThereIsKeptOnARetagLine(t *testing.T) {
	in := serialEscaped(`[   12.000001] retag-preloaded-images.sh[321]: failed to tag the image\r\n`)
	in.severity = plog.SeverityNumberError
	in.severityText = "ERROR"

	lr, _ := shapeSerial(t, in)

	w4Severity(t, lr, plog.SeverityNumberError, "ERROR")
}

func TestSerialKernel_ASeverityThatIsThereIsKeptOnAnAllowListedLine(t *testing.T) {
	in := serialEscaped(`[   12.000001] eth0: carrier lost\r\n`)
	in.severity = plog.SeverityNumberWarn
	in.severityText = "WARN"

	lr, _ := shapeSerial(t, in)

	w4Severity(t, lr, plog.SeverityNumberWarn, "WARN")
}

func TestSerialInstaller_TheLevelWordIsTheSeverityInEveryForm(t *testing.T) {
	for line, want := range map[string]string{
		`2026-12-03 10:00:00 INFO Demo step\r\n`:               "INFO",
		`2026-12-03 10:00:00,123 WARNING Demo step\r\n`:        "WARN",
		`2026-12-03 10:00:00.123 ERROR Demo step\r\n`:          "ERROR",
		`2026-12-03 10:00:00 +0000 ERROR Demo step\r\n`:        "ERROR",
		`2026-12-03 10:00:00,123 +0000 DEBUG Demo step\r\n`:    "DEBUG",
		`2026-12-03 10:00:00 UTC INFO Demo step\r\n`:           "INFO",
		`2026-12-03 10:00:00.123+00:00 CRITICAL Demo step\r\n`: "FATAL",
	} {
		lr, svc := shapeSerial(t, serialEscaped(line))

		if lr.SeverityText() != want || svc != "" {
			t.Errorf("%s: severity=%q service=%q, want %s with no service", line, lr.SeverityText(), svc, want)
		}
	}
}

func TestSerialInstaller_ALineOfAnotherFormGetsNoInstallerSeverity(t *testing.T) {
	for _, line := range []string{
		`2026-12-03 10:00:00 demo INFO later\r\n`,
		`2026-12-03 INFO Demo step\r\n`,
		`10:00:00 INFO Demo step\r\n`,
		`2026-12-03 10:00:00 info Demo step\r\n`,
	} {
		lr, _ := shapeSerial(t, serialEscaped(line))

		if lr.SeverityText() != "" {
			t.Errorf("%s: severity=%q, want none", line, lr.SeverityText())
		}
	}
}

func TestSerialInstaller_AnIndentedContinuationGetsNoService(t *testing.T) {
	for _, line := range []string{`    at demo.step (demo.py:3)\r\n`, `\tFile "demo.py", line 3\r\n`} {
		lr, svc := shapeSerial(t, serialEscaped(line))

		if svc != "" || lr.SeverityText() != "" {
			t.Errorf("%s: service=%q severity=%q, want none", line, svc, lr.SeverityText())
		}
	}
}

func TestSerialRows_AnUnparsedRowKeepsAnEmptyService(t *testing.T) {
	for _, line := range []string{`Demo.Value: 1\r\n`, `plain words only\r\n`} {
		_, svc := shapeSerial(t, serialEscaped(line))

		if svc != "" {
			t.Errorf("%s: service=%q, want empty", line, svc)
		}
	}
}

func TestSerialRows_AnExistingServiceIsKept(t *testing.T) {
	in := serialEscaped(`Reloaded demo.service.\r\n`)
	in.resource = map[string]any{"service.name": "set-before"}

	_, svc := shapeSerial(t, in)

	if svc != "set-before" {
		t.Errorf("service=%q, want set-before", svc)
	}
}
