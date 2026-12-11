// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package filelogage

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/open-telemetry/opentelemetry-collector-contrib/receiver/filelogreceiver"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/receiver/receivertest"

	"github.com/vladistan/otelcol-custom/processor/sourcetagprocessor"
	"github.com/vladistan/otelcol-custom/test/ottlparity"
)

// readOne runs a filelog receiver on one file with one line and returns what it sent.
func readOne(t *testing.T, cfg component.Config) plog.Logs {
	t.Helper()
	f := filelogreceiver.NewFactory()
	sink := new(consumertest.LogsSink)
	r, err := f.CreateLogs(context.Background(), receivertest.NewNopSettings(f.Type()), cfg, sink)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Start(context.Background(), componenttest.NewNopHost()); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Shutdown(context.Background()) }()
	deadline := time.Now().Add(20 * time.Second)
	for sink.LogRecordCount() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("no record from the receiver")
		}
		time.Sleep(20 * time.Millisecond)
	}
	return sink.AllLogs()[0]
}

func TestMigrationSnippet_SourcetagFilePathsDoWhatTheOperatorsDid(t *testing.T) {
	raw, err := os.ReadFile("../../processor/sourcetagprocessor/README.md")
	if err != nil {
		t.Fatal(err)
	}
	snippet, err := ottlparity.MigrationSnippet(string(raw))
	if err != nil {
		t.Fatal(err)
	}
	_, rows, ok := strings.Cut(string(raw), "## File paths\n")
	if ok {
		_, rows, ok = strings.Cut(rows, "```yaml\n")
	}
	rows, _, _ = strings.Cut(rows, "```")
	if !ok {
		t.Fatal("no file_paths example")
	}
	st := sourcetagprocessor.NewFactory()
	stCfg, err := ottlparity.SnippetConfig(st, rows, "sourcetag/files")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"ExampleDB/Logs/Error-1.txt", "ExampleDB/Logs/server.txt", "other/Logs/access.txt"} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), name)
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte("invented line\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			load := func(operators bool) *filelogreceiver.FileLogConfig {
				cfg, err := ottlparity.SnippetConfig(filelogreceiver.NewFactory(), snippet, "filelog/custom")
				if err != nil {
					t.Fatal(err)
				}
				c := cfg.(*filelogreceiver.FileLogConfig)
				c.InputConfig.Include = []string{path}
				c.InputConfig.StartAt = "beginning"
				if !operators {
					c.Operators = nil
				}
				return c
			}

			oldOut := readOne(t, load(true))
			newOut, err := ottlparity.ComponentLogs(st, stCfg)(context.Background(), readOne(t, load(false)))

			if err != nil {
				t.Fatal(err)
			}
			ottlparity.Check(t, ottlparity.DiffLogs(oldOut, newOut), nil)
		})
	}
}
