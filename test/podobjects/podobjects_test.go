// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// Package podobjects checks the statements of the sample cluster config that copy the
// dictionary facts out of a Pod object, with the same fixtures the dictionary SQL test reads.
package podobjects

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
	"gopkg.in/yaml.v3"

	"github.com/vladistan/otelcol-custom/test/ottlparity"
)

const (
	sampleConfig = "../configs/k8s-cluster-pod-objects.yaml"
	fixtureFile  = "../scrape/testdata/flowdict/pod_objects.json"
)

type podCase struct {
	Name     string            `json:"name"`
	At       int               `json:"at"`
	Resource map[string]string `json:"resource"`
	Existing map[string]string `json:"existing"`
	Event    map[string]any    `json:"event"`
	Expect   map[string]string `json:"expect"`
}

var placeholder = regexp.MustCompile(`\{\{t:(-?\d+)\}\}`)

// anchor is the fixed time of the fixtures in this test; the SQL test uses the clock.
var anchor = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func expand(s string) string {
	return placeholder.ReplaceAllStringFunc(s, func(m string) string {
		var sec int
		_, _ = fmt.Sscanf(placeholder.FindStringSubmatch(m)[1], "%d", &sec)
		return anchor.Add(time.Duration(sec) * time.Second).Format(time.RFC3339)
	})
}

func loadCases(t *testing.T) []podCase {
	t.Helper()
	raw, err := os.ReadFile(fixtureFile)
	if err != nil {
		t.Fatalf("read fixtures: %v", err)
	}
	var doc struct {
		Cases []podCase `json:"cases"`
	}
	if err := json.Unmarshal([]byte(expand(string(raw))), &doc); err != nil {
		t.Fatalf("parse fixtures: %v", err)
	}
	if len(doc.Cases) == 0 {
		t.Fatal("no Pod object fixtures")
	}
	return doc.Cases
}

// sampleStatements returns the statements of the pod dictionary transform in the sample config.
func sampleStatements(t *testing.T) []string {
	t.Helper()
	raw, err := os.ReadFile(sampleConfig)
	if err != nil {
		t.Fatalf("read the sample config: %v", err)
	}
	var cfg struct {
		Config struct {
			Processors map[string]struct {
				LogStatements []struct {
					Context    string   `yaml:"context"`
					Statements []string `yaml:"statements"`
				} `yaml:"log_statements"`
			} `yaml:"processors"`
		} `yaml:"config"`
	}
	if err := yaml.Unmarshal(raw, &cfg); err != nil {
		t.Fatalf("parse the sample config: %v", err)
	}
	proc, ok := cfg.Config.Processors["transform/pod_dictionary"]
	if !ok || len(proc.LogStatements) != 1 || proc.LogStatements[0].Context != "log" {
		t.Fatalf("the sample config needs one log block in transform/pod_dictionary")
	}
	return proc.LogStatements[0].Statements
}

func (c podCase) logs(t *testing.T) plog.Logs {
	t.Helper()
	in := plog.NewLogs()
	rl := in.ResourceLogs().AppendEmpty()
	for k, v := range c.Resource {
		rl.Resource().Attributes().PutStr(k, v)
	}
	rec := rl.ScopeLogs().AppendEmpty().LogRecords().AppendEmpty()
	rec.SetTimestamp(pcommon.NewTimestampFromTime(anchor.Add(time.Duration(c.At) * time.Second)))
	for k, v := range c.Existing {
		rec.Attributes().PutStr(k, v)
	}
	if err := rec.Body().SetEmptyMap().FromRaw(c.Event); err != nil {
		t.Fatalf("%s: body: %v", c.Name, err)
	}
	return in
}

func TestSampleConfig_CopiesTheDictionaryFactsOfEveryPodObject(t *testing.T) {
	proc, err := ottlparity.OTTLTransformLogs(sampleStatements(t)...)
	if err != nil {
		t.Fatalf("the statements of the sample config do not load: %v", err)
	}
	for _, c := range loadCases(t) {
		t.Run(c.Name, func(t *testing.T) {
			out, err := proc(context.Background(), c.logs(t))
			if err != nil {
				t.Fatalf("statements failed: %v", err)
			}
			got := out.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(0).Attributes().AsRaw()
			for k := range got {
				if _, existing := c.Existing[k]; !existing {
					if _, want := c.Expect[k]; !want {
						t.Errorf("unexpected attribute %s=%v", k, got[k])
					}
				}
			}
			for k, want := range c.Expect {
				if got[k] != want {
					t.Errorf("%s = %v, want %q", k, got[k], want)
				}
			}
			for k, want := range c.Existing {
				if got[k] != want {
					t.Errorf("existing attribute %s changed to %v", k, got[k])
				}
			}
		})
	}
}

func TestSampleConfig_APodWithoutStatusOrOwnerGivesNoError(t *testing.T) {
	proc, err := ottlparity.OTTLTransformLogs(sampleStatements(t)...)
	if err != nil {
		t.Fatal(err)
	}
	bodies := map[string]map[string]any{
		"no status":      {"type": "ADDED", "object": map[string]any{"metadata": map[string]any{"name": "pod-a"}}},
		"empty owners":   {"type": "ADDED", "object": map[string]any{"metadata": map[string]any{"ownerReferences": []any{}}, "status": map[string]any{"phase": "Pending"}}},
		"no object":      {"type": "BOOKMARK"},
		"pull mode body": {"metadata": map[string]any{"name": "pod-a"}},
	}
	for name, body := range bodies {
		t.Run(name, func(t *testing.T) {
			in := plog.NewLogs()
			rec := in.ResourceLogs().AppendEmpty().ScopeLogs().AppendEmpty().LogRecords().AppendEmpty()
			rec.Attributes().PutStr("k8s.resource.name", "pods")
			if err := rec.Body().SetEmptyMap().FromRaw(body); err != nil {
				t.Fatal(err)
			}
			out, err := proc(context.Background(), in)
			if err != nil {
				t.Fatalf("a Pod object without the field must pass: %v", err)
			}
			attrs := out.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(0).Attributes().AsRaw()
			for k := range attrs {
				if strings.HasPrefix(k, "k8s.pod.") {
					t.Errorf("a record without the field gained %s", k)
				}
			}
		})
	}
}

func TestSampleConfig_LeavesOtherObjectKindsAlone(t *testing.T) {
	proc, err := ottlparity.OTTLTransformLogs(sampleStatements(t)...)
	if err != nil {
		t.Fatal(err)
	}
	in := plog.NewLogs()
	rec := in.ResourceLogs().AppendEmpty().ScopeLogs().AppendEmpty().LogRecords().AppendEmpty()
	rec.Attributes().PutStr("k8s.resource.name", "events")
	if err := rec.Body().SetEmptyMap().FromRaw(map[string]any{"type": "ADDED", "object": map[string]any{
		"status": map[string]any{"podIP": "192.0.2.1"}, "metadata": map[string]any{"name": "e"}}}); err != nil {
		t.Fatal(err)
	}
	out, err := proc(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	attrs := out.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(0).Attributes().AsRaw()
	if len(attrs) != 1 {
		t.Errorf("an events record changed: %v", attrs)
	}
}

// k8s_objects takes include_initial_state on the receiver and rejects it on an object.
func TestSampleConfig_SetsIncludeInitialStateOnTheReceiver(t *testing.T) {
	raw, err := os.ReadFile(sampleConfig)
	if err != nil {
		t.Fatalf("read the sample config: %v", err)
	}
	var cfg struct {
		Config struct {
			Receivers map[string]struct {
				IncludeInitialState bool             `yaml:"include_initial_state"`
				Objects             []map[string]any `yaml:"objects"`
			} `yaml:"receivers"`
		} `yaml:"config"`
	}
	if err := yaml.Unmarshal(raw, &cfg); err != nil {
		t.Fatalf("parse the sample config: %v", err)
	}

	receiver := cfg.Config.Receivers["k8s_objects"]

	if !receiver.IncludeInitialState {
		t.Error("include_initial_state is not set on the receiver")
	}
	for _, object := range receiver.Objects {
		if _, ok := object["include_initial_state"]; ok {
			t.Errorf("object %v sets include_initial_state", object["name"])
		}
	}
}
