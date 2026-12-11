// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package gatewayparity

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"go.opentelemetry.io/collector/pdata/plog"

	"github.com/vladistan/otelcol-custom/processor/k8seventprocessor"
	"github.com/vladistan/otelcol-custom/test/ottlparity"
)

var podKeys = []string{"log.type", "k8s.container.image.primary", "k8s.event.type"}

// podBodies reads the invented Pod bodies of the k8sevent test data.
func podBodies(t *testing.T) []map[string]any {
	t.Helper()
	raw, err := os.ReadFile("../../processor/k8seventprocessor/testdata/k8sobjects-pod-keys.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Cases []struct {
			Body map[string]any `json:"body"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	var out []map[string]any
	for _, c := range doc.Cases {
		if object, ok := c.Body["object"].(map[string]any); ok && object["kind"] == "Pod" {
			out = append(out, c.Body)
		}
	}
	if len(out) == 0 {
		t.Fatal("no Pod body")
	}
	return out
}

func k8sRecord(t *testing.T, body map[string]any) plog.Logs {
	t.Helper()
	ld := plog.NewLogs()
	lr := ld.ResourceLogs().AppendEmpty().ScopeLogs().AppendEmpty().LogRecords().AppendEmpty()
	if err := lr.Body().SetEmptyMap().FromRaw(body); err != nil {
		t.Fatal(err)
	}
	return ld
}

func keysOf(t *testing.T, p ottlparity.LogsProcessor, in plog.Logs) map[string]string {
	t.Helper()
	out, err := p(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, k := range podKeys {
		if v, ok := out.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(0).Attributes().Get(k); ok {
			got[k] = v.AsString()
		}
	}
	return got
}

func podKeySnippets(t *testing.T) (ottlparity.LogsProcessor, ottlparity.LogsProcessor, string) {
	t.Helper()
	raw, err := os.ReadFile("../../docs/k8s-cluster.md")
	if err != nil {
		t.Fatal(err)
	}
	blocks, err := ottlparity.MigrationBlocks(string(raw), "")
	if err != nil {
		t.Fatal(err)
	}
	snippet, err := ottlparity.MigrationSnippet(string(raw))
	if err != nil {
		t.Fatal(err)
	}
	if len(blocks) != 2 {
		t.Fatalf("%d blocks, want the OTTL and the replacement", len(blocks))
	}
	oldP, err := ottlparity.SnippetLogs(snippet, "transform/k8s_pod_keys")
	if err != nil {
		t.Fatal(err)
	}
	f := k8seventprocessor.NewFactory()
	cfg, err := ottlparity.SnippetConfig(f, blocks[1], "k8sevent")
	if err != nil {
		t.Fatal(err)
	}
	return oldP, ottlparity.ComponentLogs(f, cfg), string(raw)
}

func TestMigrationSnippet_PodKeysMatchTheOTTLStatements(t *testing.T) {
	oldP, newP, doc := podKeySnippets(t)

	for i, body := range podBodies(t) {
		want, got := keysOf(t, oldP, k8sRecord(t, body)), keysOf(t, newP, k8sRecord(t, body))
		for _, k := range podKeys {
			if want[k] != got[k] {
				t.Errorf("body %d %s: OTTL %q, k8sevent %q", i, k, want[k], got[k])
			}
		}
	}
	for _, key := range []string{"rewrite_messages", "adjust_severity", "ottl_parity"} {
		if !strings.Contains(doc, "| `"+key+"` |") {
			t.Errorf("the config reference has no row for %s", key)
		}
	}
}

func TestK8sEvent_RecordOfNoKubernetesObjectIsUnchanged(t *testing.T) {
	_, newP, _ := podKeySnippets(t)
	same := func(_ context.Context, in plog.Logs) (plog.Logs, error) { return in, nil }
	for _, in := range []plog.Logs{newLogs(nil, nil, "plain text"), k8sRecord(t, map[string]any{"object": map[string]any{"kind": "Service"}})} {
		diff(t, same, newP, in, nil)
	}
}
