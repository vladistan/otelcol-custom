// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package tightvncprocessor

import (
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.opentelemetry.io/collector/pdata/plog"
)

// grammar splits a sample line independently of the parser: pid, tid, time, optional milliseconds,
// separator, optional marker and message.
var grammar = regexp.MustCompile(
	`^\[ *(\d+)/ *(\d+)\] (\d{4}-\d\d-\d\d \d\d:\d\d:\d\d)(?::(\d{3}))?( : |   | )(?:([+!-]) )?(\S.*)$`)

// sampleLines returns the lines of a sample file; a line that starts with "#" is a comment.
func sampleLines(t *testing.T, file string) []string {
	t.Helper()
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("read samples: %v", err)
	}
	if !strings.HasPrefix(string(raw), "# provenance: real\n# basis: ") {
		t.Errorf("%s must start with its provenance and basis lines", file)
	}
	var lines []string
	for _, line := range strings.Split(string(raw), "\n") {
		if line != "" && !strings.HasPrefix(line, "#") {
			lines = append(lines, line)
		}
	}
	return lines
}

func TestSampleFiles_EveryLineParsesIntoItsParts(t *testing.T) {
	files := []struct {
		name       string
		lines      int
		millis     bool
		separators []string
	}{
		{"testdata/level9_samples.txt", 30, true, []string{" : ", "   ", " "}},
		{"testdata/level3_samples.txt", 20, false, []string{" "}},
	}
	// Noise lines must reach the output too, so nothing is dropped here.
	cfg := utcConfig()
	cfg.DropPrefixes = []string{}

	for _, file := range files {
		t.Run(file.name, func(t *testing.T) {
			lines := sampleLines(t, file.name)
			if len(lines) != file.lines {
				t.Fatalf("lines = %d, want %d", len(lines), file.lines)
			}
			seen := map[string]bool{}
			for _, line := range lines {
				part := grammar.FindStringSubmatch(line)
				if part == nil || (part[4] != "") != file.millis {
					t.Errorf("not a sample of this file: %q", line)
					continue
				}
				seen[part[5]] = true
				got := run(t, cfg, line)
				if len(got) != 1 {
					t.Errorf("records = %d, want 1 for %q", len(got), line)
					continue
				}
				checkParts(t, got[0], part)
			}
			for _, sep := range file.separators {
				if !seen[sep] {
					t.Errorf("no sample line with separator %q", sep)
				}
			}
		})
	}
}

func checkParts(t *testing.T, got plog.LogRecord, part []string) {
	t.Helper()
	line := part[0]
	if v := attrString(got, "tightvnc.parse"); v != "<absent>" {
		t.Errorf("tightvnc.parse = %q for %q", v, line)
		return
	}
	for key, text := range map[string]string{"tightvnc.pid": part[1], "tightvnc.tid": part[2]} {
		if v := strconv.FormatInt(attrInt(got, key), 10); v != text {
			t.Errorf("%s = %s, want %s for %q", key, v, text, line)
		}
	}
	when, err := time.Parse(time.DateTime, part[3])
	if err != nil {
		t.Fatalf("sample time %q: %v", part[3], err)
	}
	millis, _ := strconv.Atoi(part[4]) // empty gives zero
	when = when.Add(time.Duration(millis) * time.Millisecond)
	if !got.Timestamp().AsTime().Equal(when) {
		t.Errorf("record time = %v, want %v for %q", got.Timestamp().AsTime(), when, line)
	}
	if v := attrString(got, "tightvnc.marker"); v != part[6] {
		t.Errorf("marker = %q, want %q for %q", v, part[6], line)
	}
	// The body starts at the message, so the separator and the marker were split off.
	if v := got.Body().Str(); v != part[7] {
		t.Errorf("body = %q, want %q", v, part[7])
	}
}
