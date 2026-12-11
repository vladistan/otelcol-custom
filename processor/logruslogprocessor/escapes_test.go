// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package logruslogprocessor

import "testing"

func TestParseLogrusText_EscapedQuotesInAValue_KeepTheWholeValue(t *testing.T) {
	info := ParseLogrusText(`time="2026-12-05T10:00:00Z" level=error msg="unable to parse \"max 0\" from file \"/sys/fs/cgroup/demo/hugetlb.1GB.events\"" error="bad \\ value"`)

	if want := `unable to parse "max 0" from file "/sys/fs/cgroup/demo/hugetlb.1GB.events"`; info.Message != want {
		t.Errorf("message = %q, want %q", info.Message, want)
	}
	if want := `bad \ value`; info.Error != want {
		t.Errorf("error = %q, want %q", info.Error, want)
	}
}
