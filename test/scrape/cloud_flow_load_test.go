// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package scrape

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/open-telemetry/opentelemetry-collector-contrib/extension/encoding/awslogsencodingextension"
	"github.com/open-telemetry/opentelemetry-collector-contrib/extension/encoding/googlecloudlogentryencodingextension"
	"github.com/open-telemetry/opentelemetry-collector-contrib/receiver/awss3receiver"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/confmap"
	"go.opentelemetry.io/collector/confmap/confmaptest"
	"go.opentelemetry.io/collector/processor/memorylimiterprocessor"

	"github.com/vladistan/otelcol-custom/exporter/flowlogexporter"
)

// Every component block of the cloud flow sample decodes over its factory default and validates,
// with the patched receiver and decoders of this repository. An unknown key fails the decode.
func TestCloudFlowSample_EveryComponentBlockLoads(t *testing.T) {
	conf, err := confmaptest.LoadConf(filepath.Join(configsDir, cloudFlowConfig))
	if err != nil {
		t.Fatalf("load %s: %v", cloudFlowConfig, err)
	}
	factories := map[string]component.Factory{
		"receivers::aws_s3/vpcflow":                          awss3receiver.NewFactory(),
		"receivers::aws_s3/gcpflow":                          awss3receiver.NewFactory(),
		"processors::memory_limiter":                         memorylimiterprocessor.NewFactory(),
		"exporters::flowlog/cloud":                           flowlogexporter.NewFactory(),
		"extensions::aws_logs_encoding/vpcflow":              awslogsencodingextension.NewFactory(),
		"extensions::google_cloud_logentry_encoding/vpcflow": googlecloudlogentryencodingextension.NewFactory(),
	}

	var blocks int
	for _, section := range []string{"receivers", "processors", "exporters", "extensions"} {
		sub, err := conf.Sub(section)
		if err != nil {
			t.Fatalf("%s: %v", section, err)
		}
		blocks += len(sub.ToStringMap())
	}
	if blocks != len(factories) {
		t.Errorf("component blocks = %d, want the %d this test loads", blocks, len(factories))
	}
	for path, factory := range factories {
		t.Run(path, func(t *testing.T) {
			loadBlock(t, conf, path, factory)
		})
	}
}

// The gateway manifest must build what the sample names, with the local copies that add its options.
func TestCloudFlowSample_TheGatewayManifestBuildsThePatchedComponents(t *testing.T) {
	manifest := string(readFile(t, "../../builder-gateway.yaml"))

	const contrib = "github.com/open-telemetry/opentelemetry-collector-contrib/"
	for _, dir := range []string{
		"receiver/awss3receiver",
		"extension/encoding/awslogsencodingextension",
		"extension/encoding/googlecloudlogentryencodingextension",
	} {
		for _, want := range []string{"- gomod: " + contrib + dir + " v", "- " + contrib + dir + " => ../../" + dir + "\n"} {
			if !strings.Contains(manifest, want) {
				t.Errorf("builder-gateway.yaml has no line %q", strings.TrimSpace(want))
			}
		}
	}
}

func loadBlock(t *testing.T, conf *confmap.Conf, path string, factory component.Factory) {
	t.Helper()
	if !conf.IsSet(path) {
		t.Fatalf("the sample has no %s", path)
	}
	block, err := conf.Sub(path)
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	cfg := factory.CreateDefaultConfig()
	if err := block.Unmarshal(cfg); err != nil {
		t.Fatalf("decode %s: %v", path, err)
	}
	if err := confmap.Validate(cfg); err != nil {
		t.Errorf("validate %s: %v", path, err)
	}
}
