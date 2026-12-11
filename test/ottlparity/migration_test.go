// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package ottlparity

import (
	"context"
	"strings"
	"testing"

	"go.opentelemetry.io/collector/pdata/plog"
)

const goodDoc = "# hostalias\n\nConfig reference.\n\n## Migration from OTTL\n\nReplace this block:\n\n```yaml\ntransform:\n  log_statements:\n    - set(log.attributes[\"a\"], \"b\")\n```\n\nwith the processor.\n\n## Other\n\n```yaml\nunrelated: true\n```\n"

func TestMigrationSnippet_GivesTheBlockUnderTheHeading(t *testing.T) {
	got, err := MigrationSnippet(goodDoc)

	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "log_statements") || strings.Contains(got, "unrelated") {
		t.Fatalf("snippet = %q", got)
	}
}

func TestMigrationSnippet_MissingOrEmpty_Fails(t *testing.T) {
	for name, doc := range map[string]string{
		"no heading":      "# hostalias\n\n```yaml\nx: 1\n```\n",
		"no block":        "## Migration from OTTL\n\nSee the old config.\n",
		"empty block":     "## Migration from OTTL\n\n```yaml\n```\n",
		"block after end": "## Migration from OTTL\n\ntext\n\n## Next\n\n```yaml\nx: 1\n```\n",
	} {
		if _, err := MigrationSnippet(doc); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}

const sectionDoc = "## Migration from OTTL\n\n```yaml\nfirst: 1\n```\n\n```yaml\nsecond: 2\n```\n\n" +
	"### Names\n\n```yaml\nprocessors:\n  transform/names:\n    log_statements:\n      - context: log\n" +
	"        statements:\n          - replace_pattern(attributes[\"a\"], \"^(x)\", \"$$1$$1\")\n```\n\n" +
	"### Empty\n\ntext\n\n## Next\n\n```yaml\nunrelated: true\n```\n"

func TestMigrationBlocks_GivesTheBlocksOfOnePartOfTheSection(t *testing.T) {
	top, err := MigrationBlocks(sectionDoc, "")
	if err != nil {
		t.Fatal(err)
	}
	named, err := MigrationBlocks(sectionDoc, "Names")
	if err != nil {
		t.Fatal(err)
	}

	if len(top) != 2 || top[0] != "first: 1\n" || top[1] != "second: 2\n" {
		t.Errorf("top blocks = %q", top)
	}
	if len(named) != 1 || !strings.Contains(named[0], "transform/names") {
		t.Errorf("named blocks = %q", named)
	}
}

func TestMigrationBlocks_MissingPartOrBlock_Fails(t *testing.T) {
	for _, title := range []string{"Absent", "Empty"} {
		if _, err := MigrationBlocks(sectionDoc, title); err == nil {
			t.Errorf("%s: want an error", title)
		}
	}
}

func TestSnippetLogs_RunsTheBlockAsTheCollectorReadsIt(t *testing.T) {
	blocks, err := MigrationBlocks(sectionDoc, "Names")
	if err != nil {
		t.Fatal(err)
	}
	p, err := SnippetLogs(blocks[0], "transform/names")
	if err != nil {
		t.Fatal(err)
	}
	ld := plog.NewLogs()
	ld.ResourceLogs().AppendEmpty().ScopeLogs().AppendEmpty().LogRecords().AppendEmpty().Attributes().PutStr("a", "xy")

	out, err := p(context.Background(), ld)

	if err != nil {
		t.Fatal(err)
	}
	got, _ := out.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(0).Attributes().Get("a")
	if got.Str() != "xxy" {
		t.Errorf("a = %q, want xxy", got.Str())
	}
}

func TestSnippetLogs_UnknownIdOrKind_Fails(t *testing.T) {
	for _, id := range []string{"transform/absent", "batch"} {
		if _, err := SnippetLogs("transform/names: {}\nbatch: {}\n", id); err == nil {
			t.Errorf("%s: want an error", id)
		}
	}
}
