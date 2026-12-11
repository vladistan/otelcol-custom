// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package journaldparity

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"

	"go.opentelemetry.io/collector/pdata/plog"
	"go.yaml.in/yaml/v3"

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

// migrationBlocks returns the old and the new configuration of the README migration section.
func migrationBlocks(t *testing.T) (oldConfig, newConfig string) {
	t.Helper()
	blocks, err := ottlparity.MigrationBlocks(journaldReadme(t), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(blocks) != 2 {
		t.Fatalf("%d blocks, want the old and the new configuration", len(blocks))
	}
	return blocks[0], blocks[1]
}

func TestMigrationSnippet_LoadsAsAProcessorConfig(t *testing.T) {
	_, snippet := migrationBlocks(t)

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

func TestMigrationSnippet_OldConfigIsRealYAMLCopiedFromTheFixtures(t *testing.T) {
	oldConfig, _ := migrationBlocks(t)
	var doc struct {
		Receivers struct {
			Journald struct {
				Operators []map[string]any `yaml:"operators"`
			} `yaml:"journald"`
		} `yaml:"receivers"`
	}

	if err := yaml.Unmarshal([]byte(oldConfig), &doc); err != nil {
		t.Fatalf("the old configuration is not YAML: %v", err)
	}

	got, _ := json.Marshal(doc.Receivers.Journald.Operators)
	want, _ := json.Marshal(roleOperators)
	if string(got) != string(want) {
		t.Errorf("the operators of the snippet differ from the fixtures:\n got %s\nwant %s", got, want)
	}
}

func TestMigrationSnippet_NewConfigIsYAMLWithTheOptions(t *testing.T) {
	_, newConfig := migrationBlocks(t)
	var doc map[string]map[string]map[string]any

	if err := yaml.Unmarshal([]byte(newConfig), &doc); err != nil {
		t.Fatalf("the new configuration is not YAML: %v", err)
	}

	opts := doc["processors"]["journald"]
	if opts["set_resource"] != true || opts["container_identity"] != true {
		t.Errorf("options = %v", opts)
	}
}
