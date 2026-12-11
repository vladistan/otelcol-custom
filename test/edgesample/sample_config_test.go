// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// Package edgesample loads edge sample configs into the receiver factory configs and checks their pipelines.
package edgesample

import (
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/confmap"
	"go.opentelemetry.io/collector/confmap/confmaptest"
	"go.opentelemetry.io/collector/receiver"

	"github.com/vladistan/otelcol-custom/receiver/ipsecreceiver"
	"github.com/vladistan/otelcol-custom/receiver/tcpstatereceiver"
)

func sampleSub(t *testing.T, file, path string) *confmap.Conf {
	t.Helper()
	conf, err := confmaptest.LoadConf("../configs/" + file)
	require.NoError(t, err)
	require.True(t, conf.IsSet(path), "%s has no %s", file, path)
	sub, err := conf.Sub(path)
	require.NoError(t, err)
	return sub
}

func pipelineList(t *testing.T, file, pipeline, key string) []any {
	t.Helper()
	list, _ := sampleSub(t, file, "service::pipelines::"+pipeline).ToStringMap()[key].([]any)
	return list
}

// loadReceiver decodes the receiver block of a sample over the factory default and validates it.
func loadReceiver(t *testing.T, file string, factory receiver.Factory) *confmap.Conf {
	t.Helper()
	block := sampleSub(t, file, "receivers::"+factory.Type().String())
	cfg := factory.CreateDefaultConfig()
	require.NoError(t, block.Unmarshal(cfg))
	require.NoError(t, confmap.Validate(cfg))
	return block
}

func interval(t *testing.T, block *confmap.Conf) time.Duration {
	t.Helper()
	text, ok := block.ToStringMap()["collection_interval"].(string)
	require.True(t, ok, "collection_interval is not written in the sample")
	d, err := time.ParseDuration(text)
	require.NoError(t, err)
	return d
}

func TestIPsecSample_LoadsAndHasResourceDetectionInTheMetricsPipeline(t *testing.T) {
	const file = "edge-ipsec.yaml"
	block := loadReceiver(t, file, ipsecreceiver.NewFactory())

	assert.Equal(t, 60*time.Second, interval(t, block))
	assert.Contains(t, pipelineList(t, file, "metrics", "receivers"), "ipsec")
	assert.Contains(t, pipelineList(t, file, "metrics", "processors"), "resource_detection")
	detectors, _ := sampleSub(t, file, "processors::resource_detection").ToStringMap()["detectors"].([]any)
	assert.True(t, slices.Contains(detectors, any("system")), "detectors = %v, want system for host.name", detectors)
}

func TestTCPStateSample_LoadsWithSixtySecondsInTheMetricsPipeline(t *testing.T) {
	const file = "edge-tcpstate.yaml"
	block := loadReceiver(t, file, tcpstatereceiver.NewFactory())

	assert.Equal(t, 60*time.Second, interval(t, block))
	assert.Contains(t, pipelineList(t, file, "metrics", "receivers"), "tcpstate")
}

// The Linux, Windows and FreeBSD edge samples keep the memory utilization that the macOS sample turns off.
func TestEdgeSamples_KeepMemoryUtilizationEnabled(t *testing.T) {
	for _, file := range []string{"local-edge.yaml", "windows-edge.yaml", "truenas-core-edge.yaml"} {
		t.Run(file, func(t *testing.T) {
			util := sampleSub(t, file, "receivers::host_metrics::scrapers::memory::metrics").ToStringMap()["system.memory.utilization"]

			assert.Equal(t, map[string]any{"enabled": true}, util)
			assert.Contains(t, pipelineList(t, file, "metrics", "receivers"), "host_metrics")
		})
	}
}
