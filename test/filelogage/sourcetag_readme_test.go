// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package filelogage

import (
	"os"
	"testing"

	"github.com/vladistan/otelcol-custom/processor/sourcetagprocessor"
	"github.com/vladistan/otelcol-custom/test/ottlparity"
)

func sourcetagReadme(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile("../../processor/sourcetagprocessor/README.md")
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestSourcetagReadme_ConfigReferenceMatchesTheConfig(t *testing.T) {
	def := sourcetagprocessor.NewFactory().CreateDefaultConfig()
	// file_fallback is a pointer so that absent means true; the reference states that value.
	on := true
	def.(*sourcetagprocessor.Config).FileFallback = &on

	if err := ottlparity.CheckConfigReference(sourcetagReadme(t), def); err != nil {
		t.Error(err)
	}
}

func TestSourcetagReadme_ConfigSnippetLoadsAndSetsEveryKey(t *testing.T) {
	blocks, err := ottlparity.ConfigBlocks(sourcetagReadme(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(blocks) != 1 {
		t.Fatalf("the config section has %d yaml blocks, want 1", len(blocks))
	}

	cfg, err := ottlparity.SnippetConfig(sourcetagprocessor.NewFactory(), blocks[0], "sourcetag/aws")

	if err != nil {
		t.Fatal(err)
	}
	c := cfg.(*sourcetagprocessor.Config)
	if c.Provider == "" || len(c.FilePaths) == 0 {
		t.Fatalf("config = %+v", c)
	}
	if row := c.FilePaths[0]; row.Contains == "" || row.ServiceName == "" || row.LogSource == "" {
		t.Errorf("row = %+v", row)
	}
}
