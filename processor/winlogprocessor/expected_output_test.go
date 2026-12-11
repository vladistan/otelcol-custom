// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package winlogprocessor

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
	"testing"
	"unicode/utf16"

	"go.opentelemetry.io/collector/pdata/plog"
)

var updateExpected = flag.Bool("update", false, "rewrite the expected-output file from the current output")

// The rows are INVENTED, in the shape of a stored event row: body and attributes, with made-up names.
const (
	inventedRowsFile     = "testdata/contextinfo-rows.jsonl"
	inventedExpectedFile = "testdata/contextinfo-rows.expected.json"
)

type expectedRecord struct {
	Body         string         `json:"body"`
	Severity     int32          `json:"severity"`
	SeverityText string         `json:"severity_text"`
	Attributes   map[string]any `json:"attributes"`
}

// Body and every attribute of every record are compared, so a difference that is not in the file fails.
func TestInventedRowsGiveTheExpectedRecordsAttributesIncluded(t *testing.T) {
	raw, err := os.ReadFile(inventedRowsFile)
	if err != nil {
		t.Fatal(err)
	}
	var rows []corpusRow
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		var row corpusRow
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			t.Fatalf("row: %v", err)
		}
		rows = append(rows, row)
	}
	var records []expectedRecord
	for _, row := range rows {
		h := newHarnessCfg(t, &Config{})
		logs := plog.NewLogs()
		row.event().toLogRecord().CopyTo(logs.ResourceLogs().AppendEmpty().ScopeLogs().AppendEmpty().LogRecords().AppendEmpty())
		if err := h.proc.ConsumeLogs(context.Background(), logs); err != nil {
			t.Fatalf("consume: %v", err)
		}
		if got := h.sink.LogRecordCount(); got != 1 {
			t.Fatalf("forwarded %d records for one row", got)
		}
		lr := h.sink.AllLogs()[0].ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(0)
		records = append(records, expectedRecord{
			Body: lr.Body().AsString(), Severity: int32(lr.SeverityNumber()), SeverityText: lr.SeverityText(),
			Attributes: lr.Attributes().AsRaw(),
		})
	}
	out, err := hookJSON(records)
	if err != nil {
		t.Fatal(err)
	}
	if *updateExpected {
		if err := os.WriteFile(inventedExpectedFile, out, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(inventedExpectedFile)
	if err != nil {
		t.Fatalf("read %s (go test -run TestInventedRows -update writes it): %v", inventedExpectedFile, err)
	}
	if !bytes.Equal(out, want) {
		t.Errorf("output differs from %s:\n%s", inventedExpectedFile, out)
	}
}

// hookJSON writes v as the pre-commit hook pretty-format-json leaves a file: sorted keys, ASCII only.
func hookJSON(v any) ([]byte, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	// A map is written with sorted keys, a struct is not. UseNumber keeps every digit.
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var generic any
	if err := dec.Decode(&generic); err != nil {
		return nil, err
	}
	var sorted bytes.Buffer
	enc := json.NewEncoder(&sorted)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(generic); err != nil {
		return nil, err
	}
	var out bytes.Buffer
	for _, r := range sorted.String() {
		if r < 0x7f {
			out.WriteRune(r)
			continue
		}
		for _, unit := range utf16.Encode([]rune{r}) {
			fmt.Fprintf(&out, `\u%04x`, unit)
		}
	}
	return out.Bytes(), nil
}

func TestHookJSONSortsKeysAndEscapesNonASCII(t *testing.T) {
	got, err := hookJSON(struct {
		Z string `json:"z"`
		A string `json:"a"`
	}{Z: "<&>", A: "\u00e9\U0001F600\x7f"})
	if err != nil {
		t.Fatal(err)
	}
	want := "{\n  \"a\": \"\\u00e9\\ud83d\\ude00\\u007f\",\n  \"z\": \"<&>\"\n}\n"
	if string(got) != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
