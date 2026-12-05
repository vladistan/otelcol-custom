// Copyright 2026 V-Lad
// SPDX-License-Identifier: Apache-2.0

package journaldparity

import (
	"context"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"

	"go.opentelemetry.io/collector/pdata/plog"

	"github.com/vladistan/otelcol-custom/processor/journaldprocessor"
	"github.com/vladistan/otelcol-custom/test/ottlparity"
)

func journaldReadme(t *testing.T) string {
	t.Helper()
	doc, err := os.ReadFile("../../processor/journaldprocessor/README.md")
	if err != nil {
		t.Fatal(err)
	}
	return string(doc)
}

func TestReadme_ConfigReferenceListsEveryKeyWithItsDefault(t *testing.T) {
	doc := journaldReadme(t)
	def := reflect.ValueOf(journaldprocessor.NewFactory().CreateDefaultConfig()).Elem()

	for i := 0; i < def.NumField(); i++ {
		value := "empty"
		if def.Field(i).Kind() == reflect.Bool {
			value = fmt.Sprintf("`%v`", def.Field(i).Bool())
		}
		row := fmt.Sprintf("| `%s` | %s |", def.Type().Field(i).Tag.Get("mapstructure"), value)
		if !strings.Contains(doc, row) {
			t.Errorf("the config reference lacks the row %s", row)
		}
	}
}

func TestMigrationSnippet_LoadsAsAProcessorConfig(t *testing.T) {
	snippet, err := ottlparity.MigrationSnippet(journaldReadme(t))
	if err != nil {
		t.Fatal(err)
	}

	cfg, err := ottlparity.SnippetConfig(journaldprocessor.NewFactory(), snippet, "journald")

	if err != nil {
		t.Fatal(err)
	}
	if c := cfg.(*journaldprocessor.Config); !c.ContainerIdentity || !c.SetResource {
		t.Errorf("config = %+v", c)
	}
}

func TestJournald_RecordWithoutAMapBodyIsUnchanged(t *testing.T) {
	f := journaldprocessor.NewFactory()
	cfg := f.CreateDefaultConfig().(*journaldprocessor.Config)
	cfg.ContainerIdentity = true
	same := func(_ context.Context, in plog.Logs) (plog.Logs, error) { return in, nil }
	in := plog.NewLogs()
	rl := in.ResourceLogs().AppendEmpty()
	rl.Resource().Attributes().PutStr("service.name", "example-app")
	rl.ScopeLogs().AppendEmpty().LogRecords().AppendEmpty().Body().SetStr("plain text")

	diffs, err := ottlparity.Compare(context.Background(), same, ottlparity.ComponentLogs(f, cfg), in)

	if err != nil {
		t.Fatal(err)
	}
	ottlparity.Check(t, diffs, nil)
}
