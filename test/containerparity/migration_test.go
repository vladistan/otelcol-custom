// Copyright 2026 V-Lad
// SPDX-License-Identifier: Apache-2.0

package containerparity

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/vladistan/otelcol-custom/processor/logshapeprocessor"
	"github.com/vladistan/otelcol-custom/test/ottlparity"
)

func TestMigrationSnippet_ContainerBodyStatementMatchesTheBranch(t *testing.T) {
	doc, err := os.ReadFile("../../docs/log-shaping.md")
	if err != nil {
		t.Fatal(err)
	}
	blocks, err := ottlparity.MigrationBlocks(string(doc), "Container log parsers")
	if err != nil {
		t.Fatal(err)
	}
	if len(blocks) != 2 {
		t.Fatalf("%d blocks, want the OTTL and the replacement", len(blocks))
	}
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
