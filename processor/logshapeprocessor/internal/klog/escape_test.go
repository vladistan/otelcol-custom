// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package klog

import "testing"

func TestParseKlog_EscapedQuotesInsideTheMessage_KeepTheWholeText(t *testing.T) {
	info := ParseKlog(`I1203 10:00:00.000001 1 a.go:1] "Mounted \"demo-vol\" ok " pod="ns/demo" err="a \"b\" c"`)

	if info.Message != `Mounted \"demo-vol\" ok ` {
		t.Fatalf("message = %q", info.Message)
	}
	want := []KV{{"pod", "ns/demo"}, {"err", `a \"b\" c`}}
	if len(info.Pairs) != 2 || info.Pairs[0] != want[0] || info.Pairs[1] != want[1] {
		t.Fatalf("pairs = %v", info.Pairs)
	}
}

func TestParseKlog_TextThatIsNotPairsAfterTheMessage_IsNotCut(t *testing.T) {
	line := `"first" and then more text`

	info := ParseKlog(`I1203 10:00:00.000001 1 a.go:1] ` + line)

	if info.Message != line || len(info.Pairs) != 0 {
		t.Fatalf("message = %q pairs = %v", info.Message, info.Pairs)
	}
}
