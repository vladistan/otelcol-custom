// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package klogprocessor

import "testing"

func TestParseKlog_EscapedQuotes_KeepTheWholeMessageAndValue(t *testing.T) {
	info := ParseKlog(`I1203 10:00:00.000001 1 a.go:1] "Mounted \"demo-vol\" ok" err="a \"b\" c"`)

	if want := `Mounted \"demo-vol\" ok`; info.Message != want {
		t.Errorf("message = %q, want %q", info.Message, want)
	}
	if want := `a \"b\" c`; info.Extra["err"] != want {
		t.Errorf("err = %q, want %q", info.Extra["err"], want)
	}
}
