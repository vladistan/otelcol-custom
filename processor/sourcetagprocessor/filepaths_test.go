// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package sourcetagprocessor

import (
	"context"
	"strings"
	"testing"

	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.opentelemetry.io/collector/pdata/plog"
)

var testPaths = []FilePath{
	{Contains: "ExampleDB", ServiceName: "database"},
	{Contains: "/app/logs/", ServiceName: "database"},
	{Contains: "/pipeline/", ServiceName: "pipeline"},
	{Contains: "/var/log/hv", ServiceName: "hypervisor"},
}

// record holds the attributes of one input record: its file name and path.
type record struct{ name, path string }

func (r record) attrs() map[string]string {
	m := map[string]string{}
	if r.name != "" {
		m["log.file.name"] = r.name
	}
	if r.path != "" {
		m["log.file.path"] = r.path
	}
	return m
}

func runRecords(t *testing.T, cfg *Config, recs ...record) plog.Logs {
	t.Helper()
	ld := plog.NewLogs()
	rl := ld.ResourceLogs().AppendEmpty()
	sl := rl.ScopeLogs().AppendEmpty()
	for _, r := range recs {
		lr := sl.LogRecords().AppendEmpty()
		for k, v := range r.attrs() {
			lr.Attributes().PutStr(k, v)
		}
		lr.Body().SetStr("line")
	}
	sink := new(consumertest.LogsSink)
	proc, err := NewFactory().CreateLogs(context.Background(), nopSettings(), cfg, sink)
	if err != nil {
		t.Fatalf("create processor: %v", err)
	}
	if err := proc.ConsumeLogs(context.Background(), ld); err != nil {
		t.Fatalf("consume: %v", err)
	}
	return sink.AllLogs()[0]
}

func runOne(t *testing.T, cfg *Config, r record) (plog.LogRecord, string, bool) {
	t.Helper()
	out := runRecords(t, cfg, r)
	rl := out.ResourceLogs().At(0)
	svc, ok := rl.Resource().Attributes().Get("service.name")
	return rl.ScopeLogs().At(0).LogRecords().At(0), svc.Str(), ok
}

func attrStr(lr plog.LogRecord, key string) (string, bool) {
	v, ok := lr.Attributes().Get(key)
	if !ok {
		return "", false
	}
	return v.Str(), true
}

func TestFilePaths_LogTypeFromFileName(t *testing.T) {
	cases := []struct {
		file, want string
		has        bool
	}{
		{"access.log", "access", true},
		{"Error.log", "Error", true},
		{"debug-2024.log", "debug", true},
		{"INFO.txt", "INFO", true},
		{"error_access.log", "error", true},
		{"access_error.log", "access", true},
		{"server.log", "", false},
		{"", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.file, func(t *testing.T) {
			lr, _, _ := runOne(t, &Config{FilePaths: testPaths}, record{name: tc.file, path: "/srv/x/" + tc.file})

			got, ok := attrStr(lr, "log_type")
			if ok != tc.has || got != tc.want {
				t.Errorf("log_type = %q (set %v), want %q (set %v)", got, ok, tc.want, tc.has)
			}
		})
	}
}

func TestFilePaths_ServiceByContains(t *testing.T) {
	cases := []struct{ name, path, want string }{
		{"first substring", "/srv/ExampleDB/Logs/ErrorLog.txt", "database"},
		{"second substring", "/srv/app/logs/out.log", "database"},
		{"middle of path", "/srv/pipeline/logs/pipeline-plain.log", "pipeline"},
		{"prefix without slash", "/var/log/hv/tasks/active", "hypervisor"},
		{"no row", "/var/log/other/thing.log", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, got, ok := runOne(t, &Config{FilePaths: testPaths}, record{name: "x.log", path: tc.path})

			if got != tc.want || ok != (tc.want != "") {
				t.Errorf("service.name = %q (set %v), want %q", got, ok, tc.want)
			}
		})
	}
}

func TestFilePaths_LastMatchingRowWins(t *testing.T) {
	_, got, _ := runOne(t, &Config{FilePaths: testPaths}, record{name: "x.log", path: "/srv/ExampleDB/pipeline/x.log"})

	if got != "pipeline" {
		t.Errorf("service.name = %q, want pipeline", got)
	}
}

func TestFilePaths_EveryFileRecordGetsSource(t *testing.T) {
	lr, _, ok := runOne(t, &Config{FilePaths: testPaths}, record{name: "x.log", path: "/var/log/other/x.log"})

	if got, _ := attrStr(lr, "log.source"); got != "file" {
		t.Errorf("log.source = %q, want file", got)
	}
	if ok {
		t.Error("service.name is set for an unlisted path")
	}
}

func TestFilePaths_RecordsOfOneResourceSplitByService(t *testing.T) {
	out := runRecords(t, &Config{FilePaths: testPaths},
		record{name: "a.log", path: "/srv/ExampleDB/a.log"},
		record{name: "b.log", path: "/srv/pipeline/b.log"},
		record{name: "c.log", path: "/srv/ExampleDB/c.log"},
		record{name: "d.log", path: "/srv/other/d.log"})

	got := map[string]int{}
	for i := 0; i < out.ResourceLogs().Len(); i++ {
		rl := out.ResourceLogs().At(i)
		svc, _ := rl.Resource().Attributes().Get("service.name")
		got[svc.Str()] += rl.ScopeLogs().At(0).LogRecords().Len()
	}
	want := map[string]int{"database": 2, "pipeline": 1, "": 1}
	for k, n := range want {
		if got[k] != n {
			t.Errorf("records with service %q = %d, want %d (all: %v)", k, got[k], n, got)
		}
	}
}

func TestFilePaths_KeepsExistingSourceAndLogType(t *testing.T) {
	ld := plog.NewLogs()
	lr := ld.ResourceLogs().AppendEmpty().ScopeLogs().AppendEmpty().LogRecords().AppendEmpty()
	lr.Attributes().PutStr("log.file.path", "/srv/pipeline/error.log")
	lr.Attributes().PutStr("log.file.name", "error.log")
	lr.Attributes().PutStr("log.source", "lldp")
	lr.Attributes().PutStr("log_type", "custom")
	sink := new(consumertest.LogsSink)
	proc, err := NewFactory().CreateLogs(context.Background(), nopSettings(), &Config{FilePaths: testPaths}, sink)
	if err != nil {
		t.Fatal(err)
	}
	if err := proc.ConsumeLogs(context.Background(), ld); err != nil {
		t.Fatal(err)
	}

	out := sink.AllLogs()[0].ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(0)
	for key, want := range map[string]string{"log.source": "lldp", "log_type": "custom"} {
		if got, _ := attrStr(out, key); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
}

func TestFilePaths_RecordWithoutFileAttributesIsUntouched(t *testing.T) {
	lr, _, ok := runOne(t, &Config{FilePaths: testPaths}, record{})

	for _, key := range []string{"log.source", "log_type"} {
		if _, has := attrStr(lr, key); has {
			t.Errorf("%s is set on a record with no file attributes", key)
		}
	}
	if ok {
		t.Error("service.name is set on a record with no file attributes")
	}
}

func TestFilePaths_OptionAbsentChangesNothing(t *testing.T) {
	lr, _, ok := runOne(t, &Config{Provider: "aws"}, record{name: "error.log", path: "/srv/ExampleDB/error.log"})

	for _, key := range []string{"log.source", "log_type"} {
		if _, has := attrStr(lr, key); has {
			t.Errorf("%s is set with no file_paths option", key)
		}
	}
	if ok {
		t.Error("service.name is set with no file_paths option")
	}
}

func TestValidate_FilePaths(t *testing.T) {
	cases := map[string]struct {
		cfg  Config
		want string
	}{
		"rows without provider": {Config{FilePaths: testPaths}, ""},
		"neither":               {Config{}, "provider"},
		"empty contains":        {Config{FilePaths: []FilePath{{ServiceName: "a"}}}, "contains"},
		"empty service":         {Config{FilePaths: []FilePath{{Contains: "/a/"}}}, "service_name"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			err := tc.cfg.Validate()

			switch {
			case tc.want == "" && err != nil:
				t.Errorf("Validate() = %v, want nil", err)
			case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
				t.Errorf("Validate() = %v, want an error naming %s", err, tc.want)
			}
		})
	}
}

var macosPaths = []FilePath{
	{Contains: "/Library/Logs/DiagnosticReports/", LogSource: "macos.diag"},
	{Contains: "/srv/ExampleDB/", ServiceName: "database"},
}

func TestFilePaths_LogSourceOfTheMatchingRowReplacesFile(t *testing.T) {
	lr, svc, ok := runOne(t, &Config{FilePaths: macosPaths}, record{name: "ExampleApp.ips", path: "/Users/example/Library/Logs/DiagnosticReports/ExampleApp.ips"})

	if got, _ := attrStr(lr, "log.source"); got != "macos.diag" {
		t.Errorf("log.source = %q, want macos.diag", got)
	}
	if ok {
		t.Errorf("service.name = %q for a row with no service_name", svc)
	}
}

func TestFilePaths_PathOfNoLogSourceRow_StillGetsFile(t *testing.T) {
	lr, svc, _ := runOne(t, &Config{FilePaths: macosPaths}, record{name: "x.log", path: "/srv/ExampleDB/x.log"})

	if got, _ := attrStr(lr, "log.source"); got != "file" {
		t.Errorf("log.source = %q, want file", got)
	}
	if svc != "database" {
		t.Errorf("service.name = %q", svc)
	}
}

func TestFilePaths_ALogSourceAlreadySet_IsKept(t *testing.T) {
	ld := plog.NewLogs()
	lr := ld.ResourceLogs().AppendEmpty().ScopeLogs().AppendEmpty().LogRecords().AppendEmpty()
	lr.Attributes().PutStr("log.file.path", "/Library/Logs/DiagnosticReports/x.crash")
	lr.Attributes().PutStr("log.source", "set-upstream")
	sink := new(consumertest.LogsSink)
	proc, err := NewFactory().CreateLogs(context.Background(), nopSettings(), &Config{FilePaths: macosPaths}, sink)
	if err != nil {
		t.Fatal(err)
	}

	if err := proc.ConsumeLogs(context.Background(), ld); err != nil {
		t.Fatal(err)
	}

	out := sink.AllLogs()[0].ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(0)
	if got, _ := attrStr(out, "log.source"); got != "set-upstream" {
		t.Errorf("log.source = %q", got)
	}
}

func TestFilePaths_ARowWithNeitherServiceNameNorLogSource_FailsValidation(t *testing.T) {
	err := (&Config{FilePaths: []FilePath{{Contains: "/x/"}}}).Validate()

	if err == nil || !strings.Contains(err.Error(), "service_name or log_source") {
		t.Fatalf("Validate() = %v", err)
	}
}
