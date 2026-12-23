// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package hostaliasparity

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vladistan/otelcol-custom/processor/hostaliasprocessor"
	"github.com/vladistan/otelcol-custom/test/ottlparity"
)

// fenced returns the first fenced block under the "## title" heading of doc.
func fenced(t *testing.T, doc, title string) string {
	t.Helper()
	_, rest, ok := strings.Cut(doc, "## "+title+"\n")
	if ok {
		_, rest, ok = strings.Cut(rest, "```yaml\n")
	}
	block, _, closed := strings.Cut(rest, "```")
	if !ok || !closed {
		t.Fatalf("no yaml block under %q", title)
	}
	return block
}

func TestMigrationSnippet_ReadmeBlockMatchesTheReadmeTable(t *testing.T) {
	raw, err := os.ReadFile("../../processor/hostaliasprocessor/README.md")
	if err != nil {
		t.Fatal(err)
	}
	doc := string(raw)
	snippet, err := ottlparity.MigrationSnippet(doc)
	if err != nil {
		t.Fatal(err)
	}
	oldP, err := ottlparity.SnippetMetrics(snippet, "transform/hostalias")
	if err != nil {
		t.Fatal(err)
	}
	table := filepath.Join(t.TempDir(), "table.yaml")
	if err := os.WriteFile(table, []byte(fenced(t, doc, "Table file")), 0o600); err != nil {
		t.Fatal(err)
	}
	f := hostaliasprocessor.NewFactory()
	config := strings.ReplaceAll(fenced(t, doc, "Configuration"), "/etc/otelcol/host-aliases.yaml", table)
	cfg, err := ottlparity.SnippetConfig(f, config, "hostalias")
	if err != nil {
		t.Fatal(err)
	}
	newP := ottlparity.ComponentMetrics(f, cfg)

	var all []ottlparity.Difference
	for _, host := range []string{"node-a.example.net", "node-c", "unlisted-host.invalid"} {
		diffs, err := ottlparity.CompareMetrics(context.Background(), oldP, newP, resourceWith("host.name", host))
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, diffs...)
	}
	// A listed host with a host.class row gets that attribute from the table, which the old OTTL host table never set.
	ottlparity.Check(t, all, []string{"resource[0].attr.host.class"})
}
