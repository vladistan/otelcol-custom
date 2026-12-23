// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package logshapeprocessor

import (
	"testing"

	"go.opentelemetry.io/collector/pdata/plog"
)

// Every value below is invented; the shapes are those of the UEFI boot menu and TPM text of a serial console.
var firmwareLines = []string{
	`Select Item: 4 x 7\r\n`,
	`LogFormat - 2 x 3A\r\n`,
	`Tcg2Protocol = 7F3A1C00\r\n`,
	`DxeTpm2MeasureBootHandler - Success\r\n`,
	`Supported PCRs - Count = 3\r\n`,
	`GetSupportedAndActivePcrs - Count = 2\r\n`,
	`ReadPcr - 5\r\n`,
}

// The widened shapes: hex Select Item numbers, the ReadPcr - HashAlg line and the Tcg2Protocol/CcMeasurementProtocol sentence.
var widenedFirmwareLines = []string{
	`Select Item: 0x26\r\n`,
	`Select Item: 0x25\r\n`,
	`Select Item: 0x19\r\n`,
	`Select Item: 0x1A x 0x7\r\n`,
	`ReadPcr - HashAlg = 0x0004, Pcr[08], digest = 54 49 BD D4 ...\r\n`,
	`None of Tcg2Protocol/CcMeasurementProtocol is installed.\r\n`,
	`None of Tcg2Protocol/CcMeasurementProtocol is installed. Extra text.\r\n`,
}

func TestSerialFirmware_EachWidenedShapeGetsTheFirmwareService(t *testing.T) {
	for _, line := range widenedFirmwareLines {
		_, res := runW4(t, serialEscaped(line))

		if got := attrText(res.Attributes(), "service.name"); got != "firmware" {
			t.Errorf("%s: service = %q, want firmware", line, got)
		}
	}
}

func TestSerialFirmware_AWidenedShapeWithDebugKeepsDebug(t *testing.T) {
	for _, line := range widenedFirmwareLines {
		in := serialEscaped(line)
		in.severity = plog.SeverityNumberDebug
		in.severityText = "DEBUG"

		lr, _ := runW4(t, in)

		w4Severity(t, lr, plog.SeverityNumberDebug, "DEBUG")
	}
}

func TestSerialFirmware_AWidenedShapeWithNoSeverityGetsInfo(t *testing.T) {
	for _, line := range widenedFirmwareLines {
		lr, _ := runW4(t, serialEscaped(line))

		w4Severity(t, lr, plog.SeverityNumberInfo, "INFO")
	}
}

func TestSerialFirmware_AWidenedShapeKeepsAnExistingService(t *testing.T) {
	for _, line := range widenedFirmwareLines {
		in := serialEscaped(line)
		in.resource = map[string]any{"service.name": "set-before"}

		_, res := runW4(t, in)

		if got := attrText(res.Attributes(), "service.name"); got != "set-before" {
			t.Errorf("%s: service = %q, want set-before", line, got)
		}
	}
}

// Each counter-example of the widened shapes: a bad hex number, a longer word, another protocol list, or text before the shape.
func TestSerialFirmware_AWidenedShapeCounterExampleGetsNoService(t *testing.T) {
	for _, line := range []string{
		`Select Item: none\r\n`, `Select Item: 0x\r\n`, `Select Item: 0x2G\r\n`, `Select Item: 26abc\r\n`,
		`ReadPcr - none\r\n`, `ReadPcr - HashAlgo\r\n`, `ReadPcr - HashAlg\r\n`, `The ReadPcr - HashAlg = 1 call\r\n`,
		`None of Tcg2Protocol is installed.\r\n`, `None of the protocols is installed.\r\n`,
		`Note: None of Tcg2Protocol/CcMeasurementProtocol is installed.\r\n`,
	} {
		_, res := runW4(t, serialEscaped(line))

		if got := attrText(res.Attributes(), "service.name"); got != "" {
			t.Errorf("%s: service = %q, want none", line, got)
		}
	}
}

func TestSerialFirmware_EachListedShapeGetsTheFirmwareService(t *testing.T) {
	for _, line := range firmwareLines {
		_, res := runW4(t, serialEscaped(line))

		if got := attrText(res.Attributes(), "service.name"); got != "firmware" {
			t.Errorf("%s: service = %q, want firmware", line, got)
		}
	}
}

func TestSerialFirmware_ARecordWithNoSeverityGetsInfo(t *testing.T) {
	for _, line := range firmwareLines {
		lr, _ := runW4(t, serialEscaped(line))

		w4Severity(t, lr, plog.SeverityNumberInfo, "INFO")
	}
}

func TestSerialFirmware_ASeverityThatIsThereIsNotTouched(t *testing.T) {
	for _, line := range firmwareLines {
		in := serialEscaped(line)
		in.severity = plog.SeverityNumberWarn
		in.severityText = "WARN"

		lr, res := runW4(t, in)

		w4Severity(t, lr, plog.SeverityNumberWarn, "WARN")
		if got := attrText(res.Attributes(), "service.name"); got != "firmware" {
			t.Errorf("%s: service = %q, want firmware", line, got)
		}
	}
}

func TestSerialFirmware_AnExistingServiceIsKept(t *testing.T) {
	in := serialEscaped(`ReadPcr - 5\r\n`)
	in.resource = map[string]any{"service.name": "set-before"}

	_, res := runW4(t, in)

	if got := attrText(res.Attributes(), "service.name"); got != "set-before" {
		t.Errorf("service = %q, want set-before", got)
	}
}

// Plain text that only looks like a menu line, and shapes that miss the anchor, get no service.
func TestSerialFirmware_AnythingElseGetsNoService(t *testing.T) {
	for _, line := range []string{
		`Select the item\r\n`, `Select Item: none\r\n`, `LogFormat - x\r\n`, `Tcg2 Protocol = 1\r\n`,
		`The ReadPcr - 5 call\r\n`, `Supported PCRs\r\n`, `Dxe MeasureBootHandler failed\r\n`,
	} {
		_, res := runW4(t, serialEscaped(line))

		if got := attrText(res.Attributes(), "service.name"); got != "" {
			t.Errorf("%s: service = %q, want none", line, got)
		}
	}
}

// With no escape label the value of msg= still ends at its closing quote, and nothing is unescaped.
func TestSerialMsg_AValueHoldingAnEscapedQuoteWithNoLabelKeepsTheBackslashes(t *testing.T) {
	lr, _ := runW4(t, serialInput(serialTag+`msg="unable \"x\" to open" level=error\r\n`))

	w4Body(t, lr, `unable \"x\" to open`)
	w4Severity(t, lr, plog.SeverityNumberError, "ERROR")
}

func TestSerialMsg_TheSameValueWithTheLabelIsUnescaped(t *testing.T) {
	lr, _ := runW4(t, serialEscaped(serialTag+`msg=\"unable \\\"x\\\" to open\" level=error\r\n`))

	w4Body(t, lr, `unable "x" to open`)
	w4Severity(t, lr, plog.SeverityNumberError, "ERROR")
}
