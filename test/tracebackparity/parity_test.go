// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// Package tracebackparity compares the OTTL that extracts a Python traceback with the logshape rule that
// sets exception.stacktrace.
package tracebackparity

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"go.opentelemetry.io/collector/pdata/plog"

	"github.com/vladistan/otelcol-custom/processor/logshapeprocessor"
	"github.com/vladistan/otelcol-custom/test/ottlparity"
)

// The edge statements that touch the traceback: copy, cut before the marker, drop exception.stacktrace.
var ottlStatements = []string{
	`set(attributes["stack_trace"], attributes["full_message"]) where attributes["full_message"] != nil and IsMatch(attributes["full_message"], "(?s).*Traceback \\(most recent call last\\):.*")`,
	`replace_pattern(attributes["stack_trace"], "(?s)^.*?(Traceback \\(most recent call last\\):)", "Traceback (most recent call last):") where attributes["stack_trace"] != nil`,
	`delete_key(attributes, "exception.stacktrace")`,
}

const (
	rec        = "resource[0].scope[0].record[0]"
	oldKey     = rec + ".attr.stack_trace"
	newKey     = rec + ".attr.exception.stacktrace"
	tb         = "Traceback (most recent call last):\n  File \"/app/main.py\", line 7, in handler\n    run()\nValueError: bad"
	prefixText = "Handler failed\nretrying\n"
)

func processors(t *testing.T) (ottlparity.LogsProcessor, ottlparity.LogsProcessor) {
	t.Helper()
	oldP, err := ottlparity.OTTLTransformLogs(ottlStatements...)
	if err != nil {
		t.Fatalf("ottl: %v", err)
	}
	f := logshapeprocessor.NewFactory()
	return oldP, ottlparity.ComponentLogs(f, f.CreateDefaultConfig())
}

func logsWith(attrs map[string]any) plog.Logs {
	ld := plog.NewLogs()
	lr := ld.ResourceLogs().AppendEmpty().ScopeLogs().AppendEmpty().LogRecords().AppendEmpty()
	lr.Body().SetStr("plain")
	lr.SetSeverityText("ERROR")
	lr.SetSeverityNumber(plog.SeverityNumberError)
	_ = lr.Attributes().FromRaw(attrs)
	return ld
}

func attrOf(t *testing.T, p ottlparity.LogsProcessor, in plog.Logs, key string) (string, bool) {
	t.Helper()
	out, err := p(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	v, ok := out.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(0).Attributes().Get(key)
	if !ok {
		return "", false
	}
	return v.AsString(), true
}

// compare runs both sides, checks the differences against approved, and returns the value each side
// put in its traceback attribute.
func compare(t *testing.T, attrs map[string]any, approved []string) (oldVal, newVal string, oldOK, newOK bool) {
	t.Helper()
	oldP, newP := processors(t)
	diffs, err := ottlparity.Compare(context.Background(), oldP, newP, logsWith(attrs))
	if err != nil {
		t.Fatal(err)
	}
	ottlparity.Check(t, diffs, approved)
	oldVal, oldOK = attrOf(t, oldP, logsWith(attrs), "stack_trace")
	newVal, newOK = attrOf(t, newP, logsWith(attrs), "exception.stacktrace")
	return
}

// By design the attribute is renamed: stack_trace becomes exception.stacktrace.
var renamed = []string{oldKey, newKey}

func TestParity_GenericFixtures(t *testing.T) {
	cases := []struct {
		name     string
		attrs    map[string]any
		approved []string
		want     string
		has      bool
	}{
		{"prefix before the traceback", map[string]any{"full_message": prefixText + tb}, renamed, tb, true},
		{"starts with the traceback", map[string]any{"full_message": tb}, renamed, tb, true},
		{"no traceback", map[string]any{"full_message": "all fine"}, nil, "", false},
		{"no full_message", map[string]any{"other": "x"}, nil, "", false},
		{"empty full_message", map[string]any{"full_message": ""}, nil, "", false},
		{"two markers cut at the first", map[string]any{"full_message": "a\n" + tb + "\nb\n" + tb}, renamed, tb + "\nb\n" + tb, true},
		{"marker with a preset exception.stacktrace", map[string]any{"full_message": tb, "exception.stacktrace": "old"}, renamed, tb, true},
		// The OTTL drops a preset exception.stacktrace on every record; the rule leaves it unless it sets it.
		{"preset exception.stacktrace and no marker", map[string]any{"full_message": "all fine", "exception.stacktrace": "old"}, []string{newKey}, "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			oldVal, newVal, oldOK, newOK := compare(t, c.attrs, c.approved)
			if c.name == "preset exception.stacktrace and no marker" {
				if oldOK || !newOK {
					t.Fatalf("expected OTTL to drop and rule to keep the preset: old %v new %v", oldOK, newOK)
				}
				return
			}
			if oldOK != c.has || newOK != c.has || oldVal != c.want || newVal != c.want {
				t.Fatalf("old %q (%v), new %q (%v), want %q (%v)", oldVal, oldOK, newVal, newOK, c.want, c.has)
			}
		})
	}
}

// quoted returns the first double-quoted Go string after key in line.
func quoted(line, key string) (string, bool) {
	_, rest, ok := strings.Cut(line, key)
	if !ok {
		return "", false
	}
	_, rest, ok = strings.Cut(rest, `"`)
	if !ok {
		return "", false
	}
	for i := 0; i < len(rest); i++ {
		switch rest[i] {
		case '\\':
			i++
		case '"':
			s, err := strconv.Unquote(`"` + rest[:i] + `"`)
			return s, err == nil
		}
	}
	return "", false
}

func TestParity_Corpus(t *testing.T) {
	dir := os.Getenv("OTEL_PARITY_CORPUS_DIR")
	if dir == "" {
		t.Skip("OTEL_PARITY_CORPUS_DIR is not set")
	}
	data, err := os.ReadFile(filepath.Join(dir, "corpus-traceback.md"))
	if err != nil {
		t.Fatal(err)
	}
	rows := 0
	for _, line := range strings.Split(string(data), "\n") {
		full, ok := quoted(line, "full_message")
		if !ok {
			continue
		}
		want, stored := quoted(line, "stack_trace =")
		if !stored && strings.Contains(line, "stack_trace equal to it") {
			want, stored = full, true
		}
		rows++
		id, _, _ := strings.Cut(line, " ")
		t.Run(id, func(t *testing.T) {
			approved := []string(nil)
			if stored {
				approved = renamed
			}
			oldVal, newVal, oldOK, newOK := compare(t, map[string]any{"full_message": full}, approved)
			if oldOK != stored || newOK != stored {
				t.Errorf("stored stack_trace %v, OTTL set %v, rule set %v", stored, oldOK, newOK)
			}
			if oldVal != want {
				t.Errorf("OTTL stack_trace differs from the stored one: %q vs %q", oldVal, want)
			}
			if newVal != want {
				t.Errorf("rule exception.stacktrace differs from the stored stack_trace: %q vs %q", newVal, want)
			}
		})
	}
	t.Logf("rows compared: %d", rows)
	if rows == 0 {
		t.Fatal("no rows with full_message found")
	}
}
