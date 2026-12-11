// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package scrape

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const parityChecksFile = "../../sql/flowlogs/checks-cloud-ingest.sql"

const parityTables = `
CREATE DATABASE flowlogs;
CREATE TABLE flowlogs.flow_log (cloud String, loader String, source_file String, received_at DateTime,
  srcaddr String, dstaddr String, bytes UInt64, packets UInt64) ENGINE = Memory;
CREATE TABLE flowlogs.flow_log_parity AS flowlogs.flow_log;
`

var checkMarker = regexp.MustCompile(`(?m)^-- check: (\S+)\s*$`)

// parityChecks splits the SQL file into named checks.
func parityChecks(t *testing.T) map[string]string {
	t.Helper()
	text := string(readFile(t, parityChecksFile))
	idx := checkMarker.FindAllStringSubmatchIndex(text, -1)
	out := map[string]string{}
	for i, m := range idx {
		end := len(text)
		if i+1 < len(idx) {
			end = idx[i+1][0]
		}
		out[text[m[2]:m[3]]] = text[m[1]:end]
	}
	return out
}

func runLocal(t *testing.T, setup, check string) string {
	t.Helper()
	bin, err := exec.LookPath("clickhouse")
	if err != nil {
		t.Skip("the clickhouse binary is not installed")
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "q.sql")
	if err := os.WriteFile(script, []byte(setup+check), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, "local", "--multiquery", "--queries-file", script,
		"--param_from=2026-01-01 00:00:00", "--param_to=2026-01-02 00:00:00")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("clickhouse local: %v\n%s", err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestParityChecks_AreNamedAndComplete(t *testing.T) {
	got := parityChecks(t)
	for _, name := range []string{"files_missing_in_parity", "files_only_in_parity", "row_count_differs", "totals_differ", "wrong_loader"} {
		if strings.TrimSpace(got[name]) == "" {
			t.Errorf("check %s is missing", name)
		}
	}
}

func TestParityChecks_AgreeingTablesGiveNoRows(t *testing.T) {
	rows := `
INSERT INTO flowlogs.flow_log VALUES
 ('aws','old','b/a1','2026-01-01 10:00:00','192.0.2.1','198.51.100.1',100,2),
 ('aws','old','b/a1','2026-01-01 10:00:00','192.0.2.2','198.51.100.2',50,1),
 ('gcp','old','b/g1','2026-01-01 11:00:00','192.0.2.3','198.51.100.3',70,1);
INSERT INTO flowlogs.flow_log_parity VALUES
 ('aws','flowlog-cloud','b/a1','2026-01-01 10:00:00','192.0.2.1','198.51.100.1',100,2),
 ('aws','flowlog-cloud','b/a1','2026-01-01 10:00:00','192.0.2.2','198.51.100.2',50,1),
 ('aws','flowlog-cloud','b/a1','2026-01-01 10:00:00','','',0,0),
 ('gcp','flowlog-cloud','b/g1','2026-01-01 11:00:00','192.0.2.3','198.51.100.3',70,1);
`
	for name, q := range parityChecks(t) {
		if out := runLocal(t, parityTables+rows, q); out != "" {
			t.Errorf("check %s gave rows for agreeing tables (an address-less NODATA row must not count):\n%s", name, out)
		}
	}
}

func TestParityChecks_FindEachDifference(t *testing.T) {
	rows := `
INSERT INTO flowlogs.flow_log VALUES
 ('aws','old','b/only-old','2026-01-01 10:00:00','192.0.2.1','198.51.100.1',10,1),
 ('aws','old','b/rows','2026-01-01 10:00:00','192.0.2.1','198.51.100.1',10,1),
 ('aws','old','b/rows','2026-01-01 10:00:00','192.0.2.2','198.51.100.2',10,1),
 ('gcp','old','b/sum','2026-01-01 10:00:00','192.0.2.3','198.51.100.3',10,1),
 ('gcp','old','b/loader','2026-01-01 10:00:00','192.0.2.4','198.51.100.4',10,1),
 ('aws','old','b/before','2025-12-01 10:00:00','192.0.2.5','198.51.100.5',10,1);
INSERT INTO flowlogs.flow_log_parity VALUES
 ('aws','flowlog-cloud','b/only-new','2026-01-01 10:00:00','192.0.2.1','198.51.100.1',10,1),
 ('aws','flowlog-cloud','b/rows','2026-01-01 10:00:00','192.0.2.1','198.51.100.1',10,1),
 ('gcp','flowlog-cloud','b/sum','2026-01-01 10:00:00','192.0.2.3','198.51.100.3',11,1),
 ('gcp','flowlogexporter','b/loader','2026-01-01 10:00:00','192.0.2.4','198.51.100.4',10,1);
`
	want := map[string]string{
		"files_missing_in_parity": "b/only-old",
		"files_only_in_parity":    "b/only-new",
		"row_count_differs":       "b/rows",
		"totals_differ":           "b/sum",
		"wrong_loader":            "flowlogexporter",
	}
	checks := parityChecks(t)
	for name, token := range want {
		out := runLocal(t, parityTables+rows, checks[name])
		if !strings.Contains(out, token) {
			t.Errorf("check %s did not report %q:\n%s", name, token, out)
		}
		if strings.Contains(out, "b/before") {
			t.Errorf("check %s reported a file outside the window:\n%s", name, out)
		}
	}
	// A file that only the old loaders or only the new component wrote is not a row-count difference.
	if out := runLocal(t, parityTables+rows, checks["row_count_differs"]); strings.Contains(out, "only") {
		t.Errorf("row_count_differs reported a one-sided file:\n%s", out)
	}
}
