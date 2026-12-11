// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// Package severityparity compares the OTTL that upper-cases the severity text with the logshape
// option normalize_severity_text.
package severityparity

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.opentelemetry.io/collector/pdata/plog"

	"github.com/vladistan/otelcol-custom/processor/logshapeprocessor"
	"github.com/vladistan/otelcol-custom/test/ottlparity"
)

// Invented statements of the same two forms the option replaces.
var genericStatements = []string{
	`set(log.severity_text, ConvertCase(log.severity_text, "upper")) where log.severity_text != ""`,
	`set(log.severity_text, "WARN") where log.severity_text == "WARNING"`,
}

type sample struct {
	text string
	num  plog.SeverityNumber
}

var samples = []sample{
	{"info", plog.SeverityNumberInfo},
	{"Info", plog.SeverityNumberInfo},
	{"WARNING", plog.SeverityNumberWarn},
	{"Warning", plog.SeverityNumberWarn},
	{"warning", plog.SeverityNumberWarn},
	{"warn", plog.SeverityNumberWarn},
	{"ERROR", plog.SeverityNumberError},
	{"", plog.SeverityNumberUnspecified},
	{"", plog.SeverityNumberInfo},
	{"Notice", plog.SeverityNumberInfo2},
	{"fatal", plog.SeverityNumberFatal},
	{"WARNING ", plog.SeverityNumberWarn},
}

func logs() plog.Logs {
	ld := plog.NewLogs()
	recs := ld.ResourceLogs().AppendEmpty().ScopeLogs().AppendEmpty().LogRecords()
	for _, s := range samples {
		lr := recs.AppendEmpty()
		lr.Body().SetStr("plain")
		lr.SetSeverityText(s.text)
		lr.SetSeverityNumber(s.num)
		lr.Attributes().PutStr("k", "v")
	}
	return ld
}

func newSide(t *testing.T) ottlparity.LogsProcessor {
	t.Helper()
	f := logshapeprocessor.NewFactory()
	cfg := f.CreateDefaultConfig().(*logshapeprocessor.Config)
	cfg.Branches = nil
	cfg.NormalizeSeverityText = true
	return ottlparity.ComponentLogs(f, cfg)
}

func compare(t *testing.T, statements []string, approved []string) int {
	t.Helper()
	oldP, err := ottlparity.OTTLTransformLogs(statements...)
	if err != nil {
		t.Fatalf("ottl: %v", err)
	}
	in := logs()
	diffs, err := ottlparity.Compare(context.Background(), oldP, newSide(t), in)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range diffs {
		t.Logf("difference %s: old %s, new %s", d.Key, d.Old, d.New)
	}
	ottlparity.Check(t, diffs, approved)
	return in.LogRecordCount()
}

func TestParity_GenericStatements(t *testing.T) {
	if n := compare(t, genericStatements, nil); n != len(samples) {
		t.Fatalf("compared %d rows, want %d", n, len(samples))
	}
}

// corpusStatements returns the statements of the severity_case block of the corpus file.
func corpusStatements(t *testing.T, dir string) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "ottl-for-17.1.md"))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	in := false
	for _, line := range strings.Split(string(data), "\n") {
		s := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(s, "transform/severity_case:"):
			in = true
		case in && strings.HasPrefix(s, "- set("):
			out = append(out, strings.TrimPrefix(s, "- "))
		case in && len(out) > 0:
			return out
		}
	}
	return out
}

func TestParity_Corpus(t *testing.T) {
	dir := os.Getenv("OTEL_PARITY_CORPUS_DIR")
	if dir == "" {
		t.Skip("OTEL_PARITY_CORPUS_DIR is not set")
	}
	st := corpusStatements(t, dir)
	if len(st) != 2 {
		t.Fatalf("found %d severity statements, want 2", len(st))
	}
	rows := compare(t, st, nil)
	t.Logf("statements: %d, rows compared: %d", len(st), rows)
}

// The comparison is not vacuous: with the option off the two sides differ on the mixed-case rows.
func TestParity_OptionOffDiffers(t *testing.T) {
	oldP, err := ottlparity.OTTLTransformLogs(genericStatements...)
	if err != nil {
		t.Fatal(err)
	}
	f := logshapeprocessor.NewFactory()
	diffs, err := ottlparity.Compare(context.Background(), oldP, ottlparity.ComponentLogs(f, f.CreateDefaultConfig()), logs())
	if err != nil {
		t.Fatal(err)
	}
	if len(diffs) == 0 {
		t.Fatal("OTTL changed nothing")
	}
}
