// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// cspell:ignore macos macosunified macosdiag
package logshapeprocessor

import (
	"testing"

	"go.opentelemetry.io/collector/pdata/plog"
)

// Every record below is INVENTED.

func serviceOf(t *testing.T, branch string, in input) string {
	t.Helper()
	_, res := onlyHarness(t, branch).run(in)
	v, ok := res.Attributes().Get("service.name")
	if !ok {
		return ""
	}
	return v.Str()
}

func TestMacosService_Unified_IsTheProcessNameOnlyWhenUnset(t *testing.T) {
	attrs := map[string]any{"log.source": "macos.unified"}
	for _, tt := range []struct {
		name, want string
		in         input
	}{
		{"unset", "example-daemon", input{body: unifiedJSON(t, nil), attrs: attrs}},
		{"set", "kept", input{body: unifiedJSON(t, nil), attrs: attrs, resource: map[string]any{"service.name": "kept"}}},
		{"no process", "", input{body: unifiedJSON(t, map[string]any{"processImagePath": nil}), attrs: attrs}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := serviceOf(t, "macosunified", tt.in); got != tt.want {
				t.Errorf("service.name = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestMacosService_Diag_UsesTheProcessThenTheFileName(t *testing.T) {
	nameless := "Date/Time:        2026-01-02 17:08:43.000 -0500\nEvent:            cpu usage\n"
	for _, tt := range []struct{ name, key, file, text, want string }{
		{"process", "log.file.name", "other_2026-01-02-170843_host.diag", macosDiagDiag, "ExampleApp"},
		{"file name", "log.file.name", "rsync_2026-01-02-170843_host.diag", nameless, "rsync"},
		{"file path", "log.file.path", "/tmp/a_b/rsync_2026-01-02-170843_host.diag", nameless, "rsync"},
		{"other shape", "log.file.name", "rsync-2026-01-02-170843.diag", nameless, ""},
		{"no prefix", "log.file.name", "_2026-01-02-170843_host.diag", nameless, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			in := input{body: tt.text, attrs: map[string]any{"log.source": "macos.diag", tt.key: tt.file}}

			if got := serviceOf(t, "macosdiag", in); got != tt.want {
				t.Errorf("service.name = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestMacosService_TwoProcessesOfOneResource_GetTheirOwnResource(t *testing.T) {
	ld := plog.NewLogs()
	rl := ld.ResourceLogs().AppendEmpty()
	rl.Resource().Attributes().PutStr("host.name", "example-mac")
	sl := rl.ScopeLogs().AppendEmpty()
	for _, proc := range []string{"alpha", "beta", "alpha"} {
		lr := sl.LogRecords().AppendEmpty()
		lr.Attributes().PutStr("log.source", "macos.unified")
		lr.Body().SetStr(unifiedJSON(t, map[string]any{"processImagePath": "/usr/libexec/" + proc}))
	}

	out := onlyHarness(t, "macosunified").runBatch(ld)

	got := map[string]int{}
	for i := range out.ResourceLogs().Len() {
		r := out.ResourceLogs().At(i)
		service := attrStr(t, r.Resource().Attributes(), "service.name")
		if host := attrStr(t, r.Resource().Attributes(), "host.name"); host != "example-mac" {
			t.Errorf("host.name = %q", host)
		}
		records := r.ScopeLogs().At(0).LogRecords()
		for j := range records.Len() {
			if name := attrStr(t, records.At(j).Attributes(), "process.executable.name"); name != service {
				t.Errorf("record of %q under service %q", name, service)
			}
		}
		got[service] += records.Len()
	}
	if got["alpha"] != 2 || got["beta"] != 1 || len(got) != 2 {
		t.Errorf("records per service = %v", got)
	}
}
