// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package scrape

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const cloudFlowConfig = "gateway-flowlog-cloud.yaml"

type cloudFlowFile struct {
	Extensions map[string]map[string]any `yaml:"extensions"`
	Receivers  map[string]struct {
		ObjectAttributes bool `yaml:"object_attributes"`
		SQS              struct {
			QueueURL string `yaml:"queue_url"`
		} `yaml:"sqs"`
		Encodings []struct {
			Extension string `yaml:"extension"`
			Suffix    string `yaml:"suffix"`
		} `yaml:"encodings"`
	} `yaml:"receivers"`
	Exporters map[string]struct {
		Table        string `yaml:"table"`
		Loader       string `yaml:"loader"`
		Routers      []any  `yaml:"routers"`
		SendingQueue struct {
			Enabled *bool `yaml:"enabled"`
		} `yaml:"sending_queue"`
		Retry struct {
			Enabled *bool `yaml:"enabled"`
		} `yaml:"retry_on_failure"`
	} `yaml:"exporters"`
	Service struct {
		Extensions []string `yaml:"extensions"`
		Pipelines  map[string]struct {
			Receivers  []string `yaml:"receivers"`
			Processors []string `yaml:"processors"`
			Exporters  []string `yaml:"exporters"`
		} `yaml:"pipelines"`
	} `yaml:"service"`
}

func loadCloudFlow(t *testing.T) (cloudFlowFile, string) {
	t.Helper()
	raw := readFile(t, filepath.Join(configsDir, cloudFlowConfig))
	var cfg cloudFlowFile
	if err := yaml.Unmarshal(raw, &cfg); err != nil {
		t.Fatalf("parse %s: %v", cloudFlowConfig, err)
	}
	return cfg, string(raw)
}

func TestCloudFlowSample_MarkedAsOwnedByTheInfraOwners(t *testing.T) {
	_, text := loadCloudFlow(t)
	head := strings.Join(strings.SplitN(text, "\n", 6)[:5], "\n")
	if !strings.Contains(head, "owned by the infra owners") {
		t.Errorf("the first comment lines must say the sample is owned by the infra owners:\n%s", head)
	}
}

func TestCloudFlowSample_ExporterFailsBackToTheReceiver(t *testing.T) {
	cfg, _ := loadCloudFlow(t)
	exp, ok := cfg.Exporters["flowlog/cloud"]
	if !ok {
		t.Fatal("exporter flowlog/cloud is not defined")
	}
	if exp.SendingQueue.Enabled == nil || *exp.SendingQueue.Enabled {
		t.Error("the queue must be explicitly off, so a failed insert returns an error to the S3 receiver")
	}
	if exp.Retry.Enabled == nil || !*exp.Retry.Enabled {
		t.Error("retry_on_failure must be on")
	}
	if len(exp.Routers) != 0 {
		t.Error("a cloud exporter has no routers")
	}
}

func TestCloudFlowSample_WritesToTheParityTableWithADistinctLoader(t *testing.T) {
	cfg, text := loadCloudFlow(t)
	exp := cfg.Exporters["flowlog/cloud"]
	if exp.Table == "" || exp.Table == "flow_log" {
		t.Errorf("table = %q: the sample writes to the parity table; switching to flow_log is a later, deliberate edit", exp.Table)
	}
	if exp.Loader == "" || exp.Loader == "flowlogexporter" {
		t.Errorf("loader = %q: it must differ from the NetFlow instance and from the old loaders", exp.Loader)
	}
	if !strings.Contains(text, "parity") {
		t.Error("the sample must explain the parity week next to the table key")
	}
}

func TestCloudFlowSample_BothDecoderOptionsAreOn(t *testing.T) {
	cfg, _ := loadCloudFlow(t)

	aws := cfg.Extensions["aws_logs_encoding/vpcflow"]
	if aws["format"] != "vpcflow" {
		t.Errorf("aws format = %v", aws["format"])
	}
	vpc, _ := aws["vpcflow"].(map[string]any)
	if vpc["file_format"] != "parquet" || vpc["raw_fields"] != true {
		t.Errorf("aws vpcflow = %v, want file_format parquet and raw_fields true", vpc)
	}

	gcp := cfg.Extensions["google_cloud_logentry_encoding/vpcflow"]
	if gcp["vpcflow_extra_fields"] != true {
		t.Errorf("gcp extension = %v, want vpcflow_extra_fields true", gcp)
	}
}

func TestCloudFlowSample_ReceiversAddTheObjectAttributesAndUseSQS(t *testing.T) {
	cfg, _ := loadCloudFlow(t)
	if len(cfg.Receivers) != 2 {
		t.Fatalf("receivers = %d, want one per cloud", len(cfg.Receivers))
	}
	for name, r := range cfg.Receivers {
		if !r.ObjectAttributes {
			t.Errorf("%s: object_attributes must be on: the exporter reads bucket, key and object time", name)
		}
		if r.SQS.QueueURL == "" {
			t.Errorf("%s: SQS mode needs a queue_url", name)
		}
		if len(r.Encodings) != 1 {
			t.Errorf("%s: want one encoding, got %d", name, len(r.Encodings))
			continue
		}
		if _, ok := cfg.Extensions[r.Encodings[0].Extension]; !ok {
			t.Errorf("%s: encoding extension %s is not defined", name, r.Encodings[0].Extension)
		}
	}
}

func TestCloudFlowSample_OnePipelineWithTheMemoryLimiterOnly(t *testing.T) {
	cfg, _ := loadCloudFlow(t)
	if len(cfg.Service.Pipelines) != 1 {
		t.Fatalf("pipelines = %d, want 1", len(cfg.Service.Pipelines))
	}
	p, ok := cfg.Service.Pipelines["logs/flowlog-cloud"]
	if !ok {
		t.Fatal("pipeline logs/flowlog-cloud is not defined")
	}
	// No batch processor: one object must stay one call, so the dedup token covers one file.
	for key, got := range map[string]struct{ list, want []string }{
		"receivers":  {p.Receivers, []string{"aws_s3/vpcflow", "aws_s3/gcpflow"}},
		"processors": {p.Processors, []string{"memory_limiter"}},
		"exporters":  {p.Exporters, []string{"flowlog/cloud"}},
	} {
		if !slices.Equal(got.list, got.want) {
			t.Errorf("%s = %v, want %v", key, got.list, got.want)
		}
	}
	for _, r := range p.Receivers {
		if _, ok := cfg.Receivers[r]; !ok {
			t.Errorf("receiver %s is not defined", r)
		}
	}
	for ext := range cfg.Extensions {
		if indexOf(cfg.Service.Extensions, ext) < 0 {
			t.Errorf("extension %s is defined but not listed in service.extensions", ext)
		}
	}
}
