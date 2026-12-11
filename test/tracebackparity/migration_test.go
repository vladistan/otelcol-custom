// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package tracebackparity

import (
	"context"
	"os"
	"strings"
	"testing"

	"go.opentelemetry.io/collector/pdata/plog"

	"github.com/vladistan/otelcol-custom/processor/logshapeprocessor"
	"github.com/vladistan/otelcol-custom/test/ottlparity"
)

func readDoc(t *testing.T) string {
	t.Helper()
	doc, err := os.ReadFile("../../docs/log-shaping.md")
	if err != nil {
		t.Fatal(err)
	}
	return string(doc)
}

func TestMigrationSnippet_RemovesTheOTTLDeleteAndTheAttributeReachesTheOutput(t *testing.T) {
	doc := readDoc(t)
	snippet, err := ottlparity.MigrationSnippet(doc)
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range ottlStatements {
		if !strings.Contains(snippet, "- "+stmt+"\n") {
			t.Errorf("the snippet lacks the compared statement %s", stmt)
		}
	}
	if !strings.Contains(snippet, "# remove this one") {
		t.Error("the snippet does not mark the delete for removal")
	}
	for _, step := range []string{"Remove the `transform/traceback` block", "remove the `delete_key` statement"} {
		if !strings.Contains(doc, step) {
			t.Errorf("the doc lacks the step %q", step)
		}
	}
	oldP, err := ottlparity.SnippetLogs(snippet, "transform/traceback")
	if err != nil {
		t.Fatal(err)
	}
	_, newP := processors(t)
	in := map[string]any{"full_message": prefixText + tb, "exception.stacktrace": "preset"}

	_, oldHas := attrOf(t, oldP, logsWith(in), "exception.stacktrace")
	got, newHas := attrOf(t, newP, logsWith(in), "exception.stacktrace")

	if oldHas {
		t.Error("the replaced block keeps exception.stacktrace")
	}
	if !newHas || got != tb {
		t.Errorf("logshape exception.stacktrace = %q (%v), want %q", got, newHas, tb)
	}
}

func TestLogshape_UnmatchedRecordIsUnchanged(t *testing.T) {
	f := logshapeprocessor.NewFactory()
	same := func(_ context.Context, in plog.Logs) (plog.Logs, error) { return in, nil }

	diffs, err := ottlparity.Compare(context.Background(), same, ottlparity.ComponentLogs(f, f.CreateDefaultConfig()),
		logsWith(map[string]any{"other": "x"}))

	if err != nil {
		t.Fatal(err)
	}
	ottlparity.Check(t, diffs, nil)
}
