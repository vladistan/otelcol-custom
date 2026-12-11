// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package sourcetagprocessor

import (
	"context"
	"reflect"
	"testing"

	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.opentelemetry.io/collector/pdata/plog"
)

// Every path below is invented.
var fallbackRows = []FilePath{{Contains: "/opt/app", ServiceName: "demo-app"}}

func fallbackConfig(fallback *bool) *Config {
	return &Config{FilePaths: fallbackRows, FileFallback: fallback}
}

func boolPtr(v bool) *bool { return &v }

func TestFilePaths_FallbackOff_UnlistedPathUntouched(t *testing.T) {
	lr, _, ok := runOne(t, fallbackConfig(boolPtr(false)), record{name: "0.log", path: "/var/log/pods/ns_pod/c/0.log"})

	if _, has := attrStr(lr, "log.source"); has {
		t.Error("log.source is set for an unlisted path")
	}
	if _, has := attrStr(lr, "log_type"); has {
		t.Error("log_type is set for an unlisted path")
	}
	if ok {
		t.Error("service.name is set for an unlisted path")
	}
}

func TestFilePaths_FallbackOff_UnlistedPathWithATypeWordInItsNameUntouched(t *testing.T) {
	lr, _, _ := runOne(t, fallbackConfig(boolPtr(false)), record{name: "error.log", path: "/var/log/pods/ns_pod/c/error.log"})

	if _, has := attrStr(lr, "log_type"); has {
		t.Error("log_type is taken from the file name of an unlisted path")
	}
}

func TestFilePaths_FallbackOff_ListedPathTagged(t *testing.T) {
	lr, svc, ok := runOne(t, fallbackConfig(boolPtr(false)), record{name: "access.log", path: "/opt/app/access.log"})

	if got, _ := attrStr(lr, "log.source"); got != "file" {
		t.Errorf("log.source = %q, want file", got)
	}
	if got, _ := attrStr(lr, "log_type"); got != "access" {
		t.Errorf("log_type = %q, want access", got)
	}
	if !ok || svc != "demo-app" {
		t.Errorf("service.name = %q (set %v), want demo-app", svc, ok)
	}
}

func TestFilePaths_FallbackOff_ListedPathTakesTheLogSourceOfItsRow(t *testing.T) {
	cfg := &Config{FilePaths: []FilePath{{Contains: "/opt/app", LogSource: "demo.file"}}, FileFallback: boolPtr(false)}

	lr, _, _ := runOne(t, cfg, record{name: "a.log", path: "/opt/app/a.log"})

	if got, _ := attrStr(lr, "log.source"); got != "demo.file" {
		t.Errorf("log.source = %q, want demo.file", got)
	}
}

func TestFilePaths_FallbackOff_AnExistingSourceIsKept(t *testing.T) {
	ld := plog.NewLogs()
	lr := ld.ResourceLogs().AppendEmpty().ScopeLogs().AppendEmpty().LogRecords().AppendEmpty()
	lr.Attributes().PutStr("log.file.path", "/opt/app/a.log")
	lr.Attributes().PutStr("log.file.name", "a.log")
	lr.Attributes().PutStr("log.source", "kept")
	sink := new(consumertest.LogsSink)
	proc, err := NewFactory().CreateLogs(context.Background(), nopSettings(), fallbackConfig(boolPtr(false)), sink)
	if err != nil {
		t.Fatal(err)
	}

	if err := proc.ConsumeLogs(context.Background(), ld); err != nil {
		t.Fatal(err)
	}

	out := sink.AllLogs()[0].ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(0)
	if got, _ := attrStr(out, "log.source"); got != "kept" {
		t.Errorf("log.source = %q, want kept", got)
	}
}

func TestFilePaths_FallbackOff_ARecordWithOnlyAFileNameIsUntouched(t *testing.T) {
	lr, _, _ := runOne(t, fallbackConfig(boolPtr(false)), record{name: "a.log"})

	if _, has := attrStr(lr, "log.source"); has {
		t.Error("log.source is set for a record with no path")
	}
}

func TestFilePaths_FallbackAbsentOrOn_BothPathsGetFile(t *testing.T) {
	for name, fallback := range map[string]*bool{"absent": nil, "on": boolPtr(true)} {
		t.Run(name, func(t *testing.T) {
			for _, path := range []string{"/opt/app/a.log", "/var/log/pods/ns_pod/c/0.log"} {
				lr, _, _ := runOne(t, fallbackConfig(fallback), record{name: "a.log", path: path})

				if got, _ := attrStr(lr, "log.source"); got != "file" {
					t.Errorf("%s: log.source = %q, want file", path, got)
				}
			}
		})
	}
}

func TestFilePaths_FallbackKey_IsTrueUnlessSetFalse(t *testing.T) {
	cases := map[string]struct {
		fallback *bool
		want     bool
	}{"absent": {nil, true}, "true": {boolPtr(true), true}, "false": {boolPtr(false), false}}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if got := fallbackConfig(c.fallback).fileFallback(); got != c.want {
				t.Errorf("fileFallback() = %v, want %v", got, c.want)
			}
		})
	}
}

func TestFilePaths_FallbackKey_HasTheConfigName(t *testing.T) {
	field, ok := reflect.TypeOf(Config{}).FieldByName("FileFallback")

	if !ok || field.Tag.Get("mapstructure") != "file_fallback" {
		t.Errorf("FileFallback tag = %q, want file_fallback", field.Tag.Get("mapstructure"))
	}
}
