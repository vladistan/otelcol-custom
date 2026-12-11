// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package scrape

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var sqlComment = regexp.MustCompile(`(?m)--.*$`)

func statements(t *testing.T, path string) []string {
	t.Helper()
	var out []string
	for _, s := range strings.Split(sqlComment.ReplaceAllString(readText(t, path), ""), ";") {
		if s = strings.Join(strings.Fields(s), " "); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func TestFlowDict_ReaderIsGrantedTheRangeViewOnly(t *testing.T) {
	files, err := filepath.Glob(flowSQLDir + "/*.sql")
	if err != nil {
		t.Fatal(err)
	}
	migrations, err := filepath.Glob(flowSQLDir + "/migrations/*.sql")
	if err != nil {
		t.Fatal(err)
	}
	var grants []string
	for _, f := range append(files, migrations...) {
		for _, s := range statements(t, f) {
			if strings.HasPrefix(strings.ToUpper(s), "GRANT ") {
				grants = append(grants, s)
			}
		}
	}
	want := "GRANT SELECT ON flowlogs.endpoint_range_v TO flow_dict_reader"
	if len(grants) != 1 || grants[0] != want {
		t.Errorf("grants = %q, want only %q", grants, want)
	}
}

// A reader with no grant on the table behind the view needs the view to read it
// with the rights of the definer, in every file that creates the view.
func TestFlowDict_ReaderRangeViewRunsWithDefinerRights(t *testing.T) {
	const head = "CREATE OR REPLACE VIEW flowlogs.endpoint_range_v ON CLUSTER default DEFINER = CURRENT_USER SQL SECURITY DEFINER AS "
	for _, f := range []string{"03-endpoint-range-view.sql", "migrations/002-endpoint-seen-ended-at.rollback.sql"} {
		found := false
		for _, s := range statements(t, filepath.Join(flowSQLDir, f)) {
			if strings.Contains(s, "VIEW flowlogs.endpoint_range_v ") {
				found = true
				if !strings.HasPrefix(s, head) {
					t.Errorf("%s: the range view must start with %q", f, head)
				}
			}
		}
		if !found {
			t.Errorf("%s: no statement creates the range view", f)
		}
	}
}

func TestFlowDict_DocsStateLoadReaderAndBacklogFeed(t *testing.T) {
	doc := strings.Join(strings.Fields(readText(t, "../../docs/flow-enrichment.md")), " ")
	for _, want := range []string{
		"must load eagerly",
		"`dictionaries_lazy_load = 0`",
		"reader account `flow_dict_reader`",
		"`SELECT` on the range view only",
		"`SQL SECURITY DEFINER`",
		"A dictionary that has never loaded makes every `INSERT` into `flow_log` fail",
		"The SQL is in `sql/flowlogs/`",
		"The AWS network interface and instance feed is a 0.3.21 backlog note",
	} {
		if !strings.Contains(doc, want) {
			t.Errorf("docs/flow-enrichment.md does not state %q", want)
		}
	}
	if strings.Contains(doc, "on the table behind it") {
		t.Error("docs/flow-enrichment.md still grants the reader the table behind the view")
	}
}
