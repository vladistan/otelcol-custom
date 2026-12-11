// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package ottlparity

import (
	"errors"
	"fmt"
	"strings"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/confmap"
	"go.opentelemetry.io/collector/processor"
	"go.yaml.in/yaml/v3"

	"github.com/open-telemetry/opentelemetry-collector-contrib/processor/filterprocessor"
	"github.com/open-telemetry/opentelemetry-collector-contrib/processor/transformprocessor"
)

// MigrationBlocks returns the fenced blocks of one part of the "## Migration from OTTL" section:
// the part under "### <title>", or with an empty title the text before the first "###" heading.
func MigrationBlocks(doc, title string) ([]string, error) {
	_, section, ok := strings.Cut(doc, migrationHeading+"\n")
	if !ok {
		return nil, errors.New(`the doc has no "` + migrationHeading + `" heading`)
	}
	section, _, _ = strings.Cut("\n"+section, "\n## ")
	if title != "" {
		if _, section, ok = strings.Cut(section, "\n### "+title+"\n"); !ok {
			return nil, fmt.Errorf("the migration section has no %q part", title)
		}
	}
	section, _, _ = strings.Cut(section, "\n### ")
	parts := strings.Split(section, "```")
	var blocks []string
	for i := 1; i+1 < len(parts); i += 2 {
		_, body, _ := strings.Cut(parts[i], "\n")
		blocks = append(blocks, body)
	}
	if len(blocks) == 0 {
		return nil, fmt.Errorf("the migration part %q has no fenced block", title)
	}
	return blocks, nil
}

// SnippetConfig loads and validates the component id of a YAML config snippet, found at the top level
// or under "processors" or "receivers". "$$" is read as "$", as the collector reads a config file.
func SnippetConfig(f component.Factory, snippet, id string) (component.Config, error) {
	var doc map[string]any
	if err := yaml.Unmarshal([]byte(strings.ReplaceAll(snippet, "$$", "$")), &doc); err != nil {
		return nil, fmt.Errorf("snippet: %w", err)
	}
	for _, group := range []string{"processors", "receivers"} {
		if inner, ok := doc[group].(map[string]any); ok {
			if _, found := inner[id]; found {
				doc = inner
			}
		}
	}
	raw, ok := doc[id]
	if !ok {
		return nil, fmt.Errorf("the snippet has no %q", id)
	}
	m, ok := raw.(map[string]any)
	if !ok && raw != nil {
		return nil, fmt.Errorf("%q is not a mapping", id)
	}
	cfg := f.CreateDefaultConfig()
	if err := confmap.NewFromStringMap(m).Unmarshal(cfg); err != nil {
		return nil, fmt.Errorf("%q: %w", id, err)
	}
	if v, ok := cfg.(interface{ Validate() error }); ok {
		if err := v.Validate(); err != nil {
			return nil, fmt.Errorf("%q: %w", id, err)
		}
	}
	return cfg, nil
}

// SnippetLogs runs the transform or filter processor id of a snippet on logs.
func SnippetLogs(snippet, id string) (LogsProcessor, error) {
	f, cfg, err := snippetOTTL(snippet, id)
	if err != nil {
		return nil, err
	}
	return ComponentLogs(f, cfg), nil
}

// SnippetMetrics runs the transform or filter processor id of a snippet on metrics.
func SnippetMetrics(snippet, id string) (MetricsProcessor, error) {
	f, cfg, err := snippetOTTL(snippet, id)
	if err != nil {
		return nil, err
	}
	return ComponentMetrics(f, cfg), nil
}

func snippetOTTL(snippet, id string) (processor.Factory, component.Config, error) {
	kind, _, _ := strings.Cut(id, "/")
	var f processor.Factory
	switch kind {
	case "transform":
		f = transformprocessor.NewFactory()
	case "filter":
		f = filterprocessor.NewFactory()
	default:
		return nil, nil, fmt.Errorf("%q is not a transform or filter processor", id)
	}
	cfg, err := SnippetConfig(f, snippet, id)
	return f, cfg, err
}
