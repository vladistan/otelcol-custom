// Copyright 2026 V-Lad
// SPDX-License-Identifier: Apache-2.0

// Package journaldparity compares the container identity operators of the edge role with the
// journald processor option that replaces them.
package journaldparity

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"unicode/utf8"

	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/confmap"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"

	"github.com/open-telemetry/opentelemetry-collector-contrib/pkg/stanza/adapter"
	"github.com/open-telemetry/opentelemetry-collector-contrib/pkg/stanza/entry"
	"github.com/open-telemetry/opentelemetry-collector-contrib/pkg/stanza/operator"
	"github.com/open-telemetry/opentelemetry-collector-contrib/pkg/stanza/operator/helper"
	_ "github.com/open-telemetry/opentelemetry-collector-contrib/pkg/stanza/operator/transformer/add"
	_ "github.com/open-telemetry/opentelemetry-collector-contrib/pkg/stanza/operator/transformer/copy"
	"github.com/open-telemetry/opentelemetry-collector-contrib/pkg/stanza/pipeline"
	"github.com/open-telemetry/opentelemetry-collector-contrib/pkg/stanza/testutil"

	"github.com/vladistan/otelcol-custom/processor/journaldprocessor"
	_ "github.com/vladistan/otelcol-custom/stanza/operator/transformer/arraytostring"
	"github.com/vladistan/otelcol-custom/test/ottlparity"
)

const fixtures = "../../processor/journaldprocessor/testdata/"

// roleOperators are the container identity operators of the edge role template, in the order the
// role runs them. Other role operators (process fields, parsers) are not part of this replacement.
var roleOperators = []map[string]any{
	{"type": "array_to_string", "field": "body.MESSAGE"},
	{"type": "array_to_string", "field": "body.CONTAINER_NAME"},
	{"type": "array_to_string", "field": "body.CONTAINER_ID"},
	{"type": "array_to_string", "field": "body.IMAGE_NAME"},
	{"type": "add", "field": `attributes["log.source"]`, "value": "journald"},
	{"type": "add", "field": `attributes["log.source"]`, "value": "docker", "if": "body.CONTAINER_NAME != nil"},
	{"type": "copy", "from": "body.CONTAINER_ID", "to": `resource["container.id"]`, "if": "body.CONTAINER_ID != nil"},
	{"type": "copy", "from": "body.CONTAINER_NAME", "to": `resource["container.name"]`, "if": "body.CONTAINER_NAME != nil"},
	{"type": "copy", "from": "body.IMAGE_NAME", "to": `resource["container.image.name"]`, "if": "body.IMAGE_NAME != nil"},
	{"type": "copy", "from": "body.CONTAINER_NAME", "to": `resource["service.name"]`, "if": "body.CONTAINER_NAME != nil"},
}

// roleStage runs the role operators, real stanza operators in a real pipeline, on each record of the
// input. Every record becomes one entry whose body is the journal map.
func roleStage(t *testing.T) ottlparity.LogsProcessor {
	t.Helper()
	return func(ctx context.Context, in plog.Logs) (plog.Logs, error) {
		set := componenttest.NewNopTelemetrySettings()
		var out []*entry.Entry
		sink := helper.NewSynchronousLogEmitter(set, func(_ context.Context, es []*entry.Entry) { out = append(out, es...) })
		var ops []operator.Config
		for _, raw := range roleOperators {
			var c operator.Config
			if err := c.Unmarshal(confmap.NewFromStringMap(raw)); err != nil {
				return plog.Logs{}, err
			}
			ops = append(ops, c)
		}
		pl, err := pipeline.Config{Operators: ops, DefaultOutput: sink}.Build(set)
		if err != nil {
			return plog.Logs{}, err
		}
		if err := pl.Start(testutil.NewUnscopedMockPersister()); err != nil {
			return plog.Logs{}, err
		}
		defer func() { _ = pl.Stop() }()
		first := pl.Operators()[0]
		for _, rl := range in.ResourceLogs().All() {
			for _, sl := range rl.ScopeLogs().All() {
				for _, lr := range sl.LogRecords().All() {
					e := entry.New()
					e.Body = lr.Body().AsRaw()
					e.Attributes = lr.Attributes().AsRaw()
					e.Resource = rl.Resource().Attributes().AsRaw()
					if err := first.Process(ctx, e); err != nil {
						return plog.Logs{}, err
					}
				}
			}
		}
		return adapter.ConvertEntries(out, "", ""), nil
	}
}

// replacement is the journald processor as the edge would run it in place of the operators.
func replacement() ottlparity.LogsProcessor {
	f := journaldprocessor.NewFactory()
	cfg := f.CreateDefaultConfig().(*journaldprocessor.Config)
	*cfg = journaldprocessor.Config{SetResource: true, ContainerIdentity: true}
	return ottlparity.ComponentLogs(f, cfg)
}

// byteExact writes each body string that holds an invalid byte or U+FFFD as hex, so the compare
// sees the raw bytes whatever way the Go version renders them.
func byteExact(stage ottlparity.LogsProcessor) ottlparity.LogsProcessor {
	return func(ctx context.Context, in plog.Logs) (plog.Logs, error) {
		out, err := stage(ctx, in)
		if err != nil {
			return out, err
		}
		for _, rl := range out.ResourceLogs().All() {
			for _, sl := range rl.ScopeLogs().All() {
				for _, lr := range sl.LogRecords().All() {
					if lr.Body().Type() == pcommon.ValueTypeMap {
						hexStrings(lr.Body().Map())
					}
				}
			}
		}
		return out, nil
	}
}

func hexStrings(m pcommon.Map) {
	for _, v := range m.All() {
		if s := v.Str(); v.Type() == pcommon.ValueTypeStr && (!utf8.ValidString(s) || strings.ContainsRune(s, utf8.RuneError)) {
			v.SetStr(fmt.Sprintf("%s% x", hexMark, s))
		}
	}
}

const hexMark = "hex: "

// onlyInvalidBytes reports that the new body is the old one with each ff byte written as U+FFFD.
func onlyInvalidBytes(old, replaced string) bool {
	return strings.Contains(old, hexMark) && old != replaced && strings.ReplaceAll(old, " ff", " ef bf bd") == replaced
}

type input struct {
	resource map[string]any
	body     map[string]any
}

// synthetic records cover the cases the fixture files do not: a pre-set service name, an id with no
// name, a full id with no short id, an array tag, a byte-array MESSAGE with an invalid byte and an
// empty name. Every value is made up.
var synthetic = []input{
	{resource: map[string]any{"service.name": "preset-service"}, body: map[string]any{
		"CONTAINER_NAME": "example-app", "CONTAINER_ID": "00000000c003", "MESSAGE": "preset service"}},
	{body: map[string]any{"CONTAINER_ID_FULL": "00000000f006" + zeros(52), "MESSAGE": "full id only"}},
	{body: map[string]any{"CONTAINER_ID": "00000000d004", "MESSAGE": "id without a name"}},
	{body: map[string]any{"CONTAINER_NAME": "example-app", "CONTAINER_TAG": []any{"tag-a", "tag-b"}, "MESSAGE": "array tag"}},
	{body: map[string]any{"CONTAINER_NAME": "example-app", "MESSAGE": []any{72.0, 105.0, 255.0}}},
	{body: map[string]any{"CONTAINER_NAME": "", "CONTAINER_ID": "00000000e005", "MESSAGE": "empty name"}},
}

func zeros(n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = '0'
	}
	return string(b)
}

// loadInput builds one resource per journal record, each with an index attribute so both sides keep
// the records apart.
func loadInput(t *testing.T) plog.Logs {
	t.Helper()
	var all []input
	for _, name := range []string{"container_records.json", "records.json"} {
		raw, err := os.ReadFile(fixtures + name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		var records []map[string]any
		if err := json.Unmarshal(raw, &records); err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		for _, r := range records {
			all = append(all, input{body: r})
		}
	}
	all = append(all, synthetic...)
	ld := plog.NewLogs()
	for i, rec := range all {
		rl := ld.ResourceLogs().AppendEmpty()
		if err := rl.Resource().Attributes().FromRaw(rec.resource); err != nil {
			t.Fatalf("resource %d: %v", i, err)
		}
		rl.Resource().Attributes().PutInt("test.record", int64(i))
		if err := rl.ScopeLogs().AppendEmpty().LogRecords().AppendEmpty().Body().SetEmptyMap().FromRaw(rec.body); err != nil {
			t.Fatalf("record %d: %v", i, err)
		}
	}
	return ld
}

const absent = "<absent>"

// Reasons that explain a difference the journald processor is meant to make. Each one is a rule of
// the replacement, not of the role operators.
const (
	reasonSetResource  = "set_resource maps the journal fields _HOSTNAME, _MACHINE_ID, _PID, _COMM and _SYSTEMD_UNIT; the role operators do not"
	reasonFullID       = "container.id takes CONTAINER_ID_FULL, else CONTAINER_ID; the role copies CONTAINER_ID only"
	reasonTagImage     = "container.image.name takes IMAGE_NAME, else a CONTAINER_TAG that is not Docker's default; the role copies IMAGE_NAME only"
	reasonAnyContainer = "log.source is docker for a record with any CONTAINER_* field; the role tests CONTAINER_NAME only"
	reasonArrayJoin    = "every CONTAINER_* array is joined; the role joins CONTAINER_NAME, CONTAINER_ID and IMAGE_NAME only"
	reasonPreset       = "a service.name the resource already has wins; the role overwrites it with CONTAINER_NAME"
	reasonEmptyName    = "an empty CONTAINER_NAME sets nothing; the role copies it to container.name and service.name"
	reasonInvalidByte  = "an invalid byte of a byte array becomes U+FFFD; the role keeps the raw byte"
)

// explain returns the reason a difference is approved, or "" when nothing explains it.
func explain(d ottlparity.Difference) string {
	switch {
	case strings.HasSuffix(d.Key, ".attr.host.id"), strings.HasSuffix(d.Key, ".attr.host.name"),
		strings.HasSuffix(d.Key, ".attr.process.command"), strings.HasSuffix(d.Key, ".attr.process.pid"):
		if d.Old == absent {
			return reasonSetResource
		}
	case strings.HasSuffix(d.Key, ".attr.service.name"):
		switch {
		case d.Old == absent && strings.HasSuffix(d.New, ".service"):
			return reasonSetResource
		case d.Old == "Str:" && d.New == absent:
			return reasonEmptyName
		case d.New == "Str:preset-service":
			return reasonPreset
		}
	case strings.HasSuffix(d.Key, ".attr.container.name"):
		if d.Old == "Str:" && d.New == absent {
			return reasonEmptyName
		}
	case strings.HasSuffix(d.Key, ".attr.container.id"):
		if d.Old == absent || strings.HasPrefix(d.New, d.Old) {
			return reasonFullID
		}
	case strings.HasSuffix(d.Key, ".attr.container.image.name"):
		if d.Old == absent {
			return reasonTagImage
		}
	case strings.HasSuffix(d.Key, ".attr.log.source"):
		if d.Old == "Str:journald" && d.New == "Str:docker" {
			return reasonAnyContainer
		}
	case strings.HasSuffix(d.Key, ".record[0].body"):
		if strings.Contains(d.Old, `"CONTAINER_TAG":[`) && strings.Contains(d.New, `"CONTAINER_TAG":"`) {
			return reasonArrayJoin
		}
		if onlyInvalidBytes(d.Old, d.New) {
			return reasonInvalidByte
		}
	}
	return ""
}

// TestParity_ContainerIdentityOperatorsAgainstTheJournaldProcessor fails for every difference that
// no reason explains, and for every reason that no difference uses.
func TestParity_ContainerIdentityOperatorsAgainstTheJournaldProcessor(t *testing.T) {
	in := loadInput(t)

	diffs, err := ottlparity.Compare(context.Background(), byteExact(roleStage(t)), byteExact(replacement()), in)
	if err != nil {
		t.Fatal(err)
	}

	var approved []string
	seen := map[string]int{}
	for _, d := range diffs {
		if r := explain(d); r != "" {
			approved = append(approved, d.Key)
			seen[r]++
		}
	}
	ottlparity.Check(t, diffs, approved)
	for _, r := range []string{reasonSetResource, reasonFullID, reasonTagImage, reasonAnyContainer, reasonArrayJoin, reasonPreset, reasonEmptyName, reasonInvalidByte} {
		if seen[r] == 0 {
			t.Errorf("no difference shows %q: the rule or the fixtures changed", r)
		}
	}
}

// resourceIndex returns the n of a key that starts with resource[n], or -1.
func resourceIndex(key string) int {
	var n int
	if _, err := fmt.Sscanf(key, "resource[%d]", &n); err != nil {
		return -1
	}
	return n
}

// TestParity_FixtureRecords_DifferOnlyInTheApprovedFields checks that a record of the fixture files
// keeps the body and the log.source the role gives it; only the synthetic records and invalid bytes
// may change them.
func TestParity_FixtureRecords_DifferOnlyInTheApprovedFields(t *testing.T) {
	in := loadInput(t)
	firstSynthetic := in.ResourceLogs().Len() - len(synthetic)

	diffs, err := ottlparity.Compare(context.Background(), byteExact(roleStage(t)), byteExact(replacement()), in)
	if err != nil {
		t.Fatal(err)
	}

	for _, d := range diffs {
		if resourceIndex(d.Key) >= firstSynthetic || explain(d) == reasonInvalidByte {
			continue
		}
		if strings.Contains(d.Key, ".attr.log.source") || strings.HasSuffix(d.Key, ".body") || strings.HasSuffix(d.Key, ".records") {
			t.Errorf("a fixture record differs in %s: old %s new %s", d.Key, d.Old, d.New)
		}
	}
}

// TestMigrationSnippet_NamesTheOptionLines checks the doc block an operator copies.
func TestMigrationSnippet_NamesTheOptionLines(t *testing.T) {
	doc, err := os.ReadFile("../../processor/journaldprocessor/README.md")
	if err != nil {
		t.Fatal(err)
	}

	snippet, err := ottlparity.MigrationSnippet(string(doc))
	if err != nil {
		t.Fatal(err)
	}

	for _, want := range []string{"container_identity: true", "set_resource: true", "array_to_string", "resource[\"service.name\"]"} {
		if !strings.Contains(snippet, want) {
			t.Errorf("the migration snippet lacks %q:\n%s", want, snippet)
		}
	}
}
