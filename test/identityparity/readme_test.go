// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package identityparity

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"go.opentelemetry.io/collector/pdata/pmetric"

	"github.com/vladistan/otelcol-custom/processor/identityprocessor"
	"github.com/vladistan/otelcol-custom/test/ottlparity"
)

func TestReadme_ConfigReferenceMatchesTheConfig(t *testing.T) {
	def := identityprocessor.NewFactory().CreateDefaultConfig()

	if err := ottlparity.CheckConfigReference(readme(t), def); err != nil {
		t.Error(err)
	}
}

func TestReadme_ConfigSnippetAndTableLoadAndSetBothNames(t *testing.T) {
	blocks, err := ottlparity.ConfigBlocks(readme(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(blocks) != 2 {
		t.Fatalf("the config section has %d yaml blocks, want a config and a table", len(blocks))
	}
	f := identityprocessor.NewFactory()
	config := strings.ReplaceAll(blocks[0], "/etc/otelcol/identity.yaml", writeTable(t, blocks[1]))
	cfg, err := ottlparity.SnippetConfig(f, config, "identity/switch-a")
	if err != nil {
		t.Fatal(err)
	}
	md := pmetric.NewMetrics()
	md.ResourceMetrics().AppendEmpty()
	p := ottlparity.ComponentMetrics(f, cfg)

	out, err := p(context.Background(), md)

	if err != nil {
		t.Fatal(err)
	}
	attrs := out.ResourceMetrics().At(0).Resource().Attributes().AsRaw()
	want := map[string]any{"service.name": "net-switch", "host.name": "switch-a.example"}
	if !reflect.DeepEqual(attrs, want) {
		t.Errorf("resource = %v, want %v", attrs, want)
	}
}

func TestReadme_RowKeysAreTheKeysOfARow(t *testing.T) {
	section, err := ottlparity.ConfigSection(readme(t))
	if err != nil {
		t.Fatal(err)
	}
	row := reflect.TypeOf(identityprocessor.Row{})
	keys := make([]string, row.NumField())
	for i := range keys {
		keys[i] = "`" + row.Field(i).Tag.Get("yaml") + "`"
	}

	want := "Row keys: " + strings.Join(keys, ", ") + "."

	if !strings.Contains(section, want) {
		t.Errorf("the config section lacks %q", want)
	}
}
