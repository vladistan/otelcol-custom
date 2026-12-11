// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package filelogage

import (
	"os"
	"slices"
	"testing"
	"time"

	"github.com/open-telemetry/opentelemetry-collector-contrib/receiver/filelogreceiver"
	"go.opentelemetry.io/collector/confmap"
	"gopkg.in/yaml.v3"
)

const proxmoxSample = "../configs/edge-proxmox-tasks.yaml"

// taskReceivers are the two task log readers of the sample, with the path each one reads.
var taskReceivers = []struct {
	id      string
	include []string
}{
	{"filelog/pbs_tasks", []string{"/var/log/proxmox-backup/tasks/*/UPID:*"}},
	{"filelog/pve_tasks", []string{"/var/log/pve/tasks/*/UPID:*"}},
}

func loadSample(t *testing.T) *confmap.Conf {
	t.Helper()
	raw, err := os.ReadFile(proxmoxSample)
	if err != nil {
		t.Fatalf("read sample config: %v", err)
	}
	var tree map[string]any
	if err := yaml.Unmarshal(raw, &tree); err != nil {
		t.Fatalf("parse sample config: %v", err)
	}
	return confmap.NewFromStringMap(tree)
}

func sampleBlock(t *testing.T, id string) map[string]any {
	t.Helper()
	block, err := loadSample(t).Sub("receivers::" + id)
	if err != nil {
		t.Fatalf("receivers::%s: %v", id, err)
	}
	return block.ToStringMap()
}

func includePaths(t *testing.T, block map[string]any) []string {
	t.Helper()
	items, ok := block["include"].([]any)
	if !ok {
		t.Fatalf("include = %v, want a list", block["include"])
	}
	paths := make([]string, 0, len(items))
	for _, item := range items {
		path, ok := item.(string)
		if !ok {
			t.Fatalf("include entry %v is not a string", item)
		}
		paths = append(paths, path)
	}
	return paths
}

func duration(t *testing.T, block map[string]any, key string) time.Duration {
	t.Helper()
	text, ok := block[key].(string)
	if !ok {
		t.Fatalf("%s = %v, want a duration string", key, block[key])
	}
	d, err := time.ParseDuration(text)
	if err != nil {
		t.Fatalf("%s = %q: %v", key, text, err)
	}
	return d
}

func TestSample_TaskLogReadersPollSlowlyAndSkipOldFiles(t *testing.T) {
	for _, tc := range taskReceivers {
		t.Run(tc.id, func(t *testing.T) {
			block := sampleBlock(t, tc.id)

			if got := duration(t, block, "poll_interval"); got != 10*time.Second {
				t.Errorf("poll_interval = %s, want 10s", got)
			}
			if got := duration(t, block, "exclude_older_than"); got != 48*time.Hour {
				t.Errorf("exclude_older_than = %s, want 48h", got)
			}
			if got := block["start_at"]; got != "end" {
				t.Errorf("start_at = %v, want end", got)
			}
			if got := block["storage"]; got != "file_storage" {
				t.Errorf("storage = %v, want file_storage", got)
			}
			if got := includePaths(t, block); !slices.Equal(got, tc.include) {
				t.Errorf("include = %q, want %q", got, tc.include)
			}
		})
	}
}

func TestSample_ArchiveKeepsOffsetsAtLeastAsLongAsTheAgeFilter(t *testing.T) {
	for _, tc := range taskReceivers {
		t.Run(tc.id, func(t *testing.T) {
			block := sampleBlock(t, tc.id)
			polls, ok := block["polls_to_archive"].(int)
			if !ok {
				t.Fatalf("polls_to_archive = %v, want an integer", block["polls_to_archive"])
			}

			kept := time.Duration(polls) * duration(t, block, "poll_interval")
			if age := duration(t, block, "exclude_older_than"); kept < age {
				t.Errorf("offsets kept for %s, shorter than the %s age filter", kept, age)
			}
		})
	}
}

func TestSample_ReceiverBlocksUnmarshalAndValidate(t *testing.T) {
	for _, tc := range taskReceivers {
		t.Run(tc.id, func(t *testing.T) {
			block, err := loadSample(t).Sub("receivers::" + tc.id)
			if err != nil {
				t.Fatalf("receivers::%s: %v", tc.id, err)
			}
			cfg := filelogreceiver.NewFactory().CreateDefaultConfig()

			if err := block.Unmarshal(cfg); err != nil {
				t.Fatalf("block does not unmarshal into the filelog config: %v", err)
			}

			if v, ok := cfg.(interface{ Validate() error }); ok {
				if err := v.Validate(); err != nil {
					t.Errorf("block is invalid: %v", err)
				}
			}
		})
	}
}

func TestSample_StorageExtensionIsDefinedAndEnabled(t *testing.T) {
	conf := loadSample(t)

	if !conf.IsSet("extensions::file_storage::directory") {
		t.Error("extensions::file_storage::directory is not set")
	}
	enabled, _ := conf.Get("service::extensions").([]any)
	var found bool
	for _, e := range enabled {
		found = found || e == "file_storage"
	}
	if !found {
		t.Errorf("service::extensions = %v, want file_storage in it", enabled)
	}
}
