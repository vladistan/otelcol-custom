// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// Package hostaliasparity compares the invented host alias OTTL statements with the host alias
// processor, which is created through its public factory.
package hostaliasparity

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.yaml.in/yaml/v3"

	"github.com/vladistan/otelcol-custom/processor/hostaliasprocessor"
	"github.com/vladistan/otelcol-custom/test/ottlparity"
)

const quoted = `"((?:[^"\\]|\\.)*)"`

var (
	aliasStatement = regexp.MustCompile(`^set\(resource\.attributes\["host\.display_name"\], ` + quoted +
		`\) where resource\.attributes\["host\.name"\] == ` + quoted + `$`)
	statementLine = regexp.MustCompile(`^\s*-\s+(\w+\(.*)$`)
)

type aliasPair struct{ host, display, statement string }

// parseAliasSection reads the statements of the host alias section: those of the alias form become
// pairs, the others are returned as uncovered.
func parseAliasSection(text string) (pairs []aliasPair, uncovered []string) {
	if i := strings.Index(text, "## Item 12"); i >= 0 {
		text = text[i+len("## Item 12"):]
	}
	if i := strings.Index(text, "\n## "); i >= 0 {
		text = text[:i]
	}
	for _, line := range strings.Split(text, "\n") {
		m := statementLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		stmt := m[1]
		if a := aliasStatement.FindStringSubmatch(stmt); a != nil {
			d, err1 := strconv.Unquote(`"` + a[1] + `"`)
			h, err2 := strconv.Unquote(`"` + a[2] + `"`)
			if err1 == nil && err2 == nil {
				pairs = append(pairs, aliasPair{host: h, display: d, statement: stmt})
				continue
			}
		}
		uncovered = append(uncovered, stmt)
	}
	return pairs, uncovered
}

func resourceWith(attrs ...string) pmetric.Metrics {
	md := pmetric.NewMetrics()
	rm := md.ResourceMetrics().AppendEmpty()
	for i := 0; i+1 < len(attrs); i += 2 {
		rm.Resource().Attributes().PutStr(attrs[i], attrs[i+1])
	}
	m := rm.ScopeMetrics().AppendEmpty().Metrics().AppendEmpty()
	m.SetName("system.uptime")
	m.SetEmptyGauge().DataPoints().AppendEmpty().SetDoubleValue(1)
	return md
}

func flipCase(s string) string {
	if u := strings.ToUpper(s); u != s {
		return u
	}
	return strings.ToLower(s)
}

// runParity compares the OTTL statements of the text with the processor on a table built from them.
func runParity(t *testing.T, text string, approved []string) {
	t.Helper()
	pairs, uncovered := parseAliasSection(text)
	for _, u := range uncovered {
		t.Errorf("statement outside the table form: %s", u)
	}
	statements := make([]string, 0, len(pairs))
	for _, p := range pairs {
		statements = append(statements, p.statement)
	}
	runParityRows(t, pairs, statements, approved)
}

// runParityRows runs the OTTL statements and the processor, loaded with the rows, on the same inputs.
func runParityRows(t *testing.T, pairs []aliasPair, statements []string, approved []string) {
	t.Helper()
	t.Logf("%d table rows, %d OTTL statements", len(pairs), len(statements))
	if len(pairs) == 0 || len(statements) == 0 {
		t.Skip("no alias rows or statements found")
	}

	var tbl strings.Builder
	for _, p := range pairs {
		fmt.Fprintf(&tbl, "- host: %s\n  display_name: %s\n", strconv.Quote(p.host), strconv.Quote(p.display))
	}
	path := filepath.Join(t.TempDir(), "table.yaml")
	if err := os.WriteFile(path, []byte(tbl.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	oldP, err := ottlparity.OTTLTransformMetrics("resource", statements...)
	if err != nil {
		t.Fatal(err)
	}
	newP := ottlparity.ComponentMetrics(hostaliasprocessor.NewFactory(), &hostaliasprocessor.Config{Table: path})

	type input struct {
		name string
		md   pmetric.Metrics
	}
	var inputs []input
	for _, p := range pairs {
		inputs = append(inputs, input{"row " + p.host, resourceWith("host.name", p.host, "host.id", "id-1")})
	}
	first := pairs[0].host
	inputs = append(inputs,
		input{"unlisted host", resourceWith("host.name", "unlisted-host.invalid")},
		input{"case differs", resourceWith("host.name", flipCase(first))},
		input{"no host.name", resourceWith("host.id", "id-2")},
		input{"existing display name, listed", resourceWith("host.name", first, "host.display_name", "Preset")},
		input{"existing display name, unlisted", resourceWith("host.name", "unlisted-host.invalid", "host.display_name", "Preset")},
	)
	var all []ottlparity.Difference
	for _, in := range inputs {
		diffs, err := ottlparity.CompareMetrics(context.Background(), oldP, newP, in.md)
		if err != nil {
			t.Fatalf("%s: %v", in.name, err)
		}
		for _, d := range diffs {
			t.Logf("%s: %s old %s new %s", in.name, d.Key, d.Old, d.New)
		}
		all = append(all, diffs...)
	}
	ottlparity.Check(t, all, approved)
}

func TestParity_InventedAliasOTTL_MatchesTheProcessor(t *testing.T) {
	text, err := os.ReadFile(filepath.Join("testdata", "parity_ottl.txt"))
	if err != nil {
		t.Fatal(err)
	}
	runParity(t, string(text), nil)
}

func TestParity_CorpusAliasOTTL_MatchesTheProcessor(t *testing.T) {
	dir := os.Getenv("OTEL_PARITY_CORPUS_DIR")
	if dir == "" {
		t.Skip("OTEL_PARITY_CORPUS_DIR is not set")
	}
	text, err := os.ReadFile(filepath.Join(dir, "ottl-for-17.1.md"))
	if err != nil {
		t.Fatal(err)
	}
	runParity(t, string(text), nil)
}

// TestParity_CorpusAliasTable_MatchesTheProcessor takes the rows and the generated statements from one
// YAML file. The loader reads a plain list, so the rows are written out as a list first.
func TestParity_CorpusAliasTable_MatchesTheProcessor(t *testing.T) {
	dir := os.Getenv("OTEL_PARITY_CORPUS_DIR")
	if dir == "" {
		t.Skip("OTEL_PARITY_CORPUS_DIR is not set")
	}
	raw, err := os.ReadFile(filepath.Join(dir, "alias-table.yaml"))
	if os.IsNotExist(err) {
		t.Skip("alias-table.yaml not in the corpus dir")
	}
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Rows []struct {
			Host        string `yaml:"host"`
			DisplayName string `yaml:"display_name"`
		} `yaml:"rows"`
		Statements []string `yaml:"generated_statements"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	var pairs []aliasPair
	for _, r := range doc.Rows {
		pairs = append(pairs, aliasPair{host: r.Host, display: r.DisplayName})
	}
	accepted := 0
	for _, st := range doc.Statements {
		if aliasStatement.MatchString(st) {
			accepted++
		} else {
			t.Errorf("statement not in the fixture parser form: %s", st)
		}
	}
	t.Logf("%d of %d statements match the alias form", accepted, len(doc.Statements))
	runParityRows(t, pairs, doc.Statements, nil)
}
