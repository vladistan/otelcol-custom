// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package severityparity

import (
	"context"
	"os"
	"testing"

	"github.com/vladistan/otelcol-custom/processor/logshapeprocessor"
	"github.com/vladistan/otelcol-custom/test/ottlparity"
)

func TestMigrationSnippet_SeverityBlockMatchesTheDocumentedOption(t *testing.T) {
	doc, err := os.ReadFile("../../docs/log-shaping.md")
	if err != nil {
		t.Fatal(err)
	}
	blocks, err := ottlparity.MigrationBlocks(string(doc), "Severity text")
	if err != nil {
		t.Fatal(err)
	}
	oldP, err := ottlparity.SnippetLogs(blocks[0], "transform/severity_case")
	if err != nil {
		t.Fatal(err)
	}
	f := logshapeprocessor.NewFactory()
	cfg, err := ottlparity.SnippetConfig(f, blocks[0], "logshape")
	if err != nil {
		t.Fatal(err)
	}

	diffs, err := ottlparity.Compare(context.Background(), oldP, ottlparity.ComponentLogs(f, cfg), logs())

	if err != nil {
		t.Fatal(err)
	}
	ottlparity.Check(t, diffs, nil)
}
