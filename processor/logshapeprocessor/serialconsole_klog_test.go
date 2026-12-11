// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package logshapeprocessor

import (
	"testing"
	"time"

	"go.opentelemetry.io/collector/pdata/plog"
)

// Generic names: the node, the file and the keys are made up.
const (
	serialKlogText = `I1127 19:22:45.034353 4419 kubelet.go:2624] "Starting sync" pod="ns/demo-0" attempt=2`
	serialKlogLine = `2026-11-27T19:22:45.034353+0000 gk3-node kubelet[4419]: ` + serialKlogText
)

func serialKlogInput(line string) input {
	in := serialInput(line)
	in.ts = time.Date(2026, 11, 27, 19, 22, 46, 0, time.UTC)
	return in
}

func TestSerialConsole_KlogText_GoesToTheKlogBranchAndKeepsTheTagFacts(t *testing.T) {
	lr, res := runW4(t, serialKlogInput(serialKlogLine))
	bare, bareRes := runW4(t, input{body: serialKlogText, ts: time.Date(2026, 11, 27, 19, 22, 46, 0, time.UTC)})

	if lr.Body().Str() != bare.Body().Str() || lr.Body().Str() == "" {
		t.Fatalf("body = %q, the klog branch gives %q", lr.Body().Str(), bare.Body().Str())
	}
	w4Time(t, lr, time.Date(2026, 11, 27, 19, 22, 45, 34353000, time.UTC))
	w4Severity(t, lr, plog.SeverityNumberInfo, "INFO")
	if got := attrStr(t, lr.Attributes(), "code.file.path"); got != "kubelet.go" {
		t.Fatalf("code.file.path = %q", got)
	}
	attrInt(t, lr.Attributes(), "code.line.number", 2624)
	if got := attrStr(t, res.Attributes(), "service.name"); got != "kubelet" {
		t.Fatalf("service.name = %q, want the tag", got)
	}
	attrInt(t, lr.Attributes(), "process.pid", 4419)
	if got := attrStr(t, res.Attributes(), "host.name"); got != "gk3-cluster-a-nap-w7v5" {
		t.Fatalf("host.name = %q", got)
	}
	if got := attrStr(t, lr.Attributes(), "log.record.original"); got != serialKlogLine {
		t.Fatalf("log.record.original = %q", got)
	}
	_ = bareRes
}

func TestSerialConsole_KlogTextWithAnotherPid_KeepsThePidOfTheTag(t *testing.T) {
	line := `2026-11-27T19:22:45.034353+0000 gk3-node kubelet[4419]: W1127 19:22:45.034353 7 kubelet.go:1] "x"`

	lr, _ := runW4(t, serialKlogInput(line))

	attrInt(t, lr.Attributes(), "process.pid", 4419)
	w4Severity(t, lr, plog.SeverityNumberWarn, "WARN")
}

func TestSerialConsole_TextWithoutKlogHeader_KeepsTheSerialConsoleShape(t *testing.T) {
	lr, res := runW4(t, serialInput(serialGcfsd))

	w4Body(t, lr, "mounted layer")
	if got := attrStr(t, res.Attributes(), "service.name"); got != "gcfsd-v2" {
		t.Fatalf("service.name = %q", got)
	}
	absent(t, lr.Attributes(), "code.file.path", "code.line.number")
}

func TestSerialConsole_KlogLookAlikeWithNoValidDate_IsNotHandedOver(t *testing.T) {
	line := `2026-11-27T19:22:45.034353+0000 gk3-node kubelet[4419]: I1327 19:22:45.034353 4419 kubelet.go:2624] "msg" key=value`

	lr, res := runW4(t, serialKlogInput(line))

	absent(t, lr.Attributes(), "code.file.path", "code.line.number")
	if got := attrStr(t, res.Attributes(), "service.name"); got != "kubelet" {
		t.Fatalf("service.name = %q", got)
	}
	if got := lr.Body().Str(); got == "" {
		t.Fatal("body empty")
	}
}
