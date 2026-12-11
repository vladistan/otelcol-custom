// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package journaldprocessor

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"reflect"
	"sort"
	"testing"

	"go.opentelemetry.io/collector/pdata/plog"
)

var update = flag.Bool("update", false, "rewrite the expected-output files in testdata")

// loadRecords reads a fixture file of journal records.
func loadRecords(t *testing.T, name string) []map[string]any {
	t.Helper()
	raw, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	var records []map[string]any
	if err := json.Unmarshal(raw, &records); err != nil {
		t.Fatalf("parse %s: %v", name, err)
	}
	return records
}

// sortedBody appends a record whose body keys are in alphabetical order, so a rendered batch is stable.
func sortedBody(t *testing.T, sl plog.ScopeLogs, body map[string]any) plog.LogRecord {
	t.Helper()
	keys := make([]string, 0, len(body))
	for k := range body {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	lr := sl.LogRecords().AppendEmpty()
	m := lr.Body().SetEmptyMap()
	for _, k := range keys {
		if err := m.PutEmpty(k).FromRaw(body[k]); err != nil {
			t.Fatalf("set %s: %v", k, err)
		}
	}
	return lr
}

// batchOf returns one empty-resource ResourceLogs that holds every record.
func batchOf(t *testing.T, records []map[string]any) plog.Logs {
	t.Helper()
	ld := plog.NewLogs()
	sl := ld.ResourceLogs().AppendEmpty().ScopeLogs().AppendEmpty()
	for _, body := range records {
		sortedBody(t, sl, body)
	}
	return ld
}

// dumpLogs renders a batch as indented JSON, in the order the processor wrote it.
func dumpLogs(t *testing.T, ld plog.Logs) json.RawMessage {
	t.Helper()
	raw, err := (&plog.JSONMarshaler{}).MarshalLogs(ld)
	if err != nil {
		t.Fatalf("marshal logs: %v", err)
	}
	var out bytes.Buffer
	if err := json.Indent(&out, raw, "", "  "); err != nil {
		t.Fatalf("indent logs: %v", err)
	}
	return out.Bytes()
}

// checkExpected compares got with the named file, or rewrites the file under -update.
func checkExpected(t *testing.T, name string, got map[string]json.RawMessage) {
	t.Helper()
	rendered, err := json.MarshalIndent(got, "", "  ")
	if err != nil {
		t.Fatalf("marshal expected: %v", err)
	}
	rendered = append(rendered, '\n')
	path := "testdata/" + name
	if *update {
		if err := os.WriteFile(path, rendered, 0o644); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v (run with -update to create it)", path, err)
	}
	if !sameJSON(t, want, rendered) {
		t.Errorf("output differs from %s; run with -update after checking the diff", path)
	}
}

// sameJSON compares two documents by value, so a formatter that reorders keys or escapes
// characters in the stored file does not fail the test.
func sameJSON(t *testing.T, a, b []byte) bool {
	t.Helper()
	var av, bv any
	if err := json.Unmarshal(a, &av); err != nil {
		t.Fatalf("parse expected file: %v", err)
	}
	if err := json.Unmarshal(b, &bv); err != nil {
		t.Fatalf("parse rendered output: %v", err)
	}
	return reflect.DeepEqual(av, bv)
}

// existingVariants are the configurations whose output the new option must leave as it was.
func existingVariants() map[string]*Config {
	skip := extendedConfig()
	skip.SkipWhenResourceHas = []string{"container.name"}
	skip.DropUnmappedUnderscore = true
	keep := extendedConfig()
	keep.BodyFromMessage = false
	return map[string]*Config{
		"default":           defaultConfig(),
		"extended":          extendedConfig(),
		"extended_skip":     skip,
		"extended_map_body": keep,
	}
}

func TestExpectedOutput_ExistingMappingIsUnchanged(t *testing.T) {
	records := append(loadRecords(t, "records.json"), loadRecords(t, "container_records.json")...)
	got := map[string]json.RawMessage{}
	for name, cfg := range existingVariants() {
		got[name] = dumpLogs(t, run(t, cfg, batchOf(t, records)))
	}
	checkExpected(t, "expected_existing_mapping.json", got)
}
