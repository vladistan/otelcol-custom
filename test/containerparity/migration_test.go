// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package containerparity

import (
	"context"
	"os"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/vladistan/otelcol-custom/processor/logshapeprocessor"
	"github.com/vladistan/otelcol-custom/test/ottlparity"
)

// containerBlocks returns the three blocks of the container log parsers part: the old parsers, the
// old OTTL statement and the replacement.
func containerBlocks(t *testing.T) []string {
	t.Helper()
	doc, err := os.ReadFile("../../docs/log-shaping.md")
	if err != nil {
		t.Fatal(err)
	}
	blocks, err := ottlparity.MigrationBlocks(string(doc), "Container log parsers")
	if err != nil {
		t.Fatal(err)
	}
	if len(blocks) != 3 {
		t.Fatalf("%d blocks, want the parsers, the OTTL and the replacement", len(blocks))
	}
	return blocks
}

func TestMigrationSnippet_ContainerBodyStatementMatchesTheBranch(t *testing.T) {
	blocks := containerBlocks(t)[1:]
	if dir := os.Getenv("OTEL_PARITY_CORPUS_DIR"); dir != "" {
		if stmt := containerLogsStatement(t, dir); !strings.Contains(blocks[0], "- "+stmt+"\n") {
			t.Error("the snippet statement differs from the edge statement")
		}
	}
	ottl, err := ottlparity.SnippetLogs(blocks[0], "transform/http_body")
	if err != nil {
		t.Fatal(err)
	}
	f := logshapeprocessor.NewFactory()
	cfg, err := ottlparity.SnippetConfig(f, blocks[1], "logshape")
	if err != nil {
		t.Fatal(err)
	}
	line := `INFO:     203.0.113.9:4000 - "POST /chat/completions HTTP/1.1" 200 OK`

	diffs, err := ottlparity.Compare(context.Background(), afterParser("litellm_http", ottl), ottlparity.ComponentLogs(f, cfg), input(line))

	if err != nil {
		t.Fatal(err)
	}
	ottlparity.Check(t, diffs, httpAttrRenames)
}

// snippetParser is one entry of the old parsers block.
type snippetParser struct {
	Match      string `yaml:"match"`
	ANSIStrip  bool   `yaml:"ansi_strip"`
	Regex      string `yaml:"regex"`
	BodyFrom   string `yaml:"body_from"`
	RenameHTTP bool   `yaml:"rename_http"`
}

func TestMigrationSnippet_OldParsersAreRealYAMLCopiedFromTheFixtures(t *testing.T) {
	var doc map[string]yaml.Node
	if err := yaml.Unmarshal([]byte(containerBlocks(t)[0]), &doc); err != nil {
		t.Fatalf("the old parsers are not YAML: %v", err)
	}

	for name, want := range parsers {
		node, ok := doc[name]
		if !ok {
			t.Errorf("the snippet has no parser %q", name)
			continue
		}
		var got snippetParser
		if err := node.Decode(&got); err != nil {
			t.Fatalf("parser %q: %v", name, err)
		}
		if got.Regex != want.re.String() {
			t.Errorf("parser %q: regex differs from the fixture:\n got %s\nwant %s", name, got.Regex, want.re)
		}
		if wantMatch := want.match != nil; (got.Match != "") != wantMatch || (wantMatch && got.Match != want.match.String()) {
			t.Errorf("parser %q: match = %q, want %v", name, got.Match, want.match)
		}
		if got.ANSIStrip != want.ansi || got.BodyFrom != want.bodyFrom || got.RenameHTTP != want.http {
			t.Errorf("parser %q: options = %+v", name, got)
		}
	}
	if len(doc)-1 != len(parsers) {
		t.Errorf("the snippet has %d parsers and a severity map, the fixtures have %d parsers", len(doc), len(parsers))
	}
}

func TestMigrationSnippet_SeverityMapMatchesTheFixture(t *testing.T) {
	var doc struct {
		SeverityMap map[string]string `yaml:"severity_map"`
	}
	if err := yaml.Unmarshal([]byte(containerBlocks(t)[0]), &doc); err != nil {
		t.Fatal(err)
	}

	if len(doc.SeverityMap) != len(severityMap) {
		t.Errorf("the snippet maps %d words, the fixture %d", len(doc.SeverityMap), len(severityMap))
	}
	for word, number := range severityMap {
		if got := doc.SeverityMap[word]; !strings.EqualFold(got, number.String()) {
			t.Errorf("severity of %q is %q in the snippet, want %q", word, got, number)
		}
	}
}
