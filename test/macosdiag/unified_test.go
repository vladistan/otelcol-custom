// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// cspell:ignore macos macosunified
package macosdiag

import (
	"bufio"
	"context"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"

	"github.com/vladistan/otelcol-custom/processor/logshapeprocessor"
	"github.com/vladistan/otelcol-custom/test/ottlparity"
)

// The lines in testdata/invented-unified.ndjson are INVENTED: the fields of a `log` line in ndjson
// form, with made-up names, paths, ids and times. No line of a real log is used.

const unifiedFixture = "invented-unified.ndjson"

// unifiedPipelineRecords is what macos_log_stream gives the pipeline: one record per ndjson line, the
// whole line as a string Body, with log.source set.
func unifiedPipelineRecords(t *testing.T) plog.Logs {
	t.Helper()
	file, err := os.Open("testdata/" + unifiedFixture)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := file.Close(); err != nil {
			t.Errorf("close %s: %v", unifiedFixture, err)
		}
	})
	ld := plog.NewLogs()
	sl := ld.ResourceLogs().AppendEmpty().ScopeLogs().AppendEmpty()
	sc := bufio.NewScanner(file)
	sc.Buffer(make([]byte, 0, 1<<20), 1<<20)
	for sc.Scan() {
		lr := sl.LogRecords().AppendEmpty()
		lr.Body().SetStr(sc.Text())
		lr.SetTimestamp(pcommon.NewTimestampFromTime(time.Date(2026, 12, 2, 6, 0, 0, 0, time.UTC)))
		lr.Attributes().PutStr("log.source", "macos.unified")
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return ld
}

func shapeUnified(t *testing.T, in plog.Logs) []plog.LogRecord {
	t.Helper()
	f := logshapeprocessor.NewFactory()
	cfg := f.CreateDefaultConfig()
	if err := sampleSub(t, "processors::logshape/macos_unified").Unmarshal(cfg); err != nil {
		t.Fatal(err)
	}
	out, err := ottlparity.ComponentLogs(f, cfg)(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	var recs []plog.LogRecord
	for ri := 0; ri < out.ResourceLogs().Len(); ri++ {
		scopes := out.ResourceLogs().At(ri).ScopeLogs()
		for si := 0; si < scopes.Len(); si++ {
			for i := 0; i < scopes.At(si).LogRecords().Len(); i++ {
				recs = append(recs, scopes.At(si).LogRecords().At(i))
			}
		}
	}
	return recs
}

func TestSample_UnifiedPipeline_ShapesTheLineBeforeTheResourceBlocks(t *testing.T) {
	procs, _ := sampleSub(t, "service::pipelines::logs/macos_unified").ToStringMap()["processors"].([]any)
	var names []string
	for _, p := range procs {
		names = append(names, p.(string))
	}

	shape := slices.Index(names, "logshape/macos_unified")
	detect := slices.Index(names, "resource_detection")
	if shape < 0 || detect < 0 || shape >= detect {
		t.Errorf("processors = %v, want logshape/macos_unified before resource_detection", names)
	}
	if branches, _ := sampleSub(t, "processors::logshape/macos_unified").ToStringMap()["branches"].([]any); len(branches) != 1 || branches[0] != "macosunified" {
		t.Errorf("logshape/macos_unified branches = %v, want only macosunified", branches)
	}
}

func TestUnified_ThroughTheSampleLogshape_GivesMessageTimeSeverityAndAttributes(t *testing.T) {
	recs := shapeUnified(t, unifiedPipelineRecords(t))

	if len(recs) != 3 {
		t.Fatalf("got %d records, want 3", len(recs))
	}
	for i, want := range []struct {
		body, sev, pid, name, activity string
		at                             time.Time
	}{
		{"example-daemon: connection to 192.0.2.10 failed with 61", "ERROR", "123", "example-daemon", "", time.Date(2026, 12, 2, 4, 36, 1, 16401000, time.UTC)},
		{"assertion failed in ExampleModule", "FATAL", "456", "Example App", "1289", time.Date(2026, 12, 2, 4, 0, 0, 500000000, time.UTC)},
		{"cache size %d", "DEBUG", "123", "example-daemon", "", time.Date(2026, 12, 2, 4, 0, 2, 0, time.UTC)},
	} {
		// Records are grouped by service.name, so find each one by its time.
		at := slices.IndexFunc(recs, func(r plog.LogRecord) bool { return r.Timestamp().AsTime().Equal(want.at) })
		if at < 0 {
			t.Errorf("record %d: no record with time %v", i, want.at)
			continue
		}
		r := recs[at]
		if r.Body().Str() != want.body {
			t.Errorf("record %d: body = %q, want %q", i, r.Body().Str(), want.body)
		}
		if r.SeverityText() != want.sev {
			t.Errorf("record %d: severity = %q, want %q", i, r.SeverityText(), want.sev)
		}
		if !r.Timestamp().AsTime().Equal(want.at) {
			t.Errorf("record %d: time = %v, want %v", i, r.Timestamp().AsTime(), want.at)
		}
		a := r.Attributes()
		if v, _ := a.Get("process.pid"); v.AsString() != want.pid {
			t.Errorf("record %d: process.pid = %v, want %s", i, v.AsRaw(), want.pid)
		}
		if v, _ := a.Get("process.executable.name"); v.AsString() != want.name {
			t.Errorf("record %d: process.executable.name = %q, want %q", i, v.AsString(), want.name)
		}
		got, has := "", false
		if v, ok := a.Get("macos.activity_id"); ok {
			got, has = v.AsString(), true
		}
		if has != (want.activity != "") || got != want.activity {
			t.Errorf("record %d: macos.activity_id = %q (present %v), want %q", i, got, has, want.activity)
		}
		if src, _ := a.Get("log.source"); src.AsString() != "macos.unified" {
			t.Errorf("record %d: log.source = %q", i, src.AsString())
		}
	}
}

func TestUnified_ThroughTheSampleLogshape_KeepsNoBinaryDetailAndNoRawLine(t *testing.T) {
	for i, r := range shapeUnified(t, unifiedPipelineRecords(t)) {
		for _, banned := range []string{"backtrace", "00000000-0000-0000-0000-000000000001", "00000000-0000-0000-0000-000000000002", "machTimestamp", "senderProgramCounter"} {
			if strings.Contains(r.Body().Str(), banned) {
				t.Errorf("record %d: the body holds %q", i, banned)
			}
			r.Attributes().Range(func(k string, v pcommon.Value) bool {
				if strings.Contains(k, banned) || strings.Contains(v.AsString(), banned) {
					t.Errorf("record %d: attribute %s=%v holds %q", i, k, v.AsRaw(), banned)
				}
				return true
			})
		}
		if strings.HasPrefix(r.Body().Str(), "{") {
			t.Errorf("record %d: the body is still the JSON line", i)
		}
	}
}

func TestUnified_ADiagReportThroughTheUnifiedBlock_IsNotTouched(t *testing.T) {
	ld := plog.NewLogs()
	lr := ld.ResourceLogs().AppendEmpty().ScopeLogs().AppendEmpty().LogRecords().AppendEmpty()
	lr.Body().SetStr("Process: ExampleApp [1234]")
	lr.Attributes().PutStr("log.source", "macos.diag")

	recs := shapeUnified(t, ld)

	if len(recs) != 1 || recs[0].Body().Str() != "Process: ExampleApp [1234]" {
		t.Errorf("a report record changed: %v", recs)
	}
}
