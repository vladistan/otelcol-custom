// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package macosdiag

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/open-telemetry/opentelemetry-collector-contrib/receiver/hostmetricsreceiver"
)

// processReceiver is the receiver block of the per-process scraper in the sample.
const processReceiver = "host_metrics/process"

// seriesPerProcess is the most series one process gives for each metric on macOS: process.cpu.time has the
// states user and system, the others have one series. A metric that is on and not in this table fails the
// test, so a new metric must be counted here first.
var seriesPerProcess = map[string]int{
	"process.cpu.time":       2,
	"process.memory.usage":   1,
	"process.memory.virtual": 1,
}

// processDefaults lists the metrics of the process scraper that are on unless the sample turns them off.
var processDefaults = []string{"process.cpu.time", "process.disk.io", "process.memory.usage", "process.memory.virtual"}

func processScraper(t *testing.T) map[string]any {
	t.Helper()
	scrapers, _ := sampleBlock(t, processReceiver)["scrapers"].(map[string]any)
	process, ok := scrapers["process"].(map[string]any)
	if !ok {
		t.Fatalf("receivers::%s has no process scraper: %v", processReceiver, scrapers)
	}
	return process
}

func TestSample_ProcessScraper_LoadsAsAHostMetricsConfigAndValidates(t *testing.T) {
	cfg := hostmetricsreceiver.NewFactory().CreateDefaultConfig()

	if err := sampleSub(t, "receivers::"+processReceiver).Unmarshal(cfg); err != nil {
		t.Fatalf("the block does not load: %v", err)
	}

	if v, ok := cfg.(interface{ Validate() error }); ok {
		if err := v.Validate(); err != nil {
			t.Fatalf("the block does not validate: %v", err)
		}
	}
}

func TestSample_ProcessScraper_IncludesAShortListOfNamesAndMutesErrors(t *testing.T) {
	process := processScraper(t)

	include, _ := process["include"].(map[string]any)
	names, _ := include["names"].([]any)
	if len(names) == 0 || len(names) > 10 {
		t.Errorf("include.names has %d names, want 1 to 10", len(names))
	}
	if got := include["match_type"]; got != "strict" {
		t.Errorf("include.match_type = %v, want strict", got)
	}
	if got := process["mute_process_all_errors"]; got != true {
		t.Errorf("mute_process_all_errors = %v, want true", got)
	}
}

func TestSample_ProcessScraper_GivesFewerThanFiftySeries(t *testing.T) {
	process := processScraper(t)
	include, _ := process["include"].(map[string]any)
	names, _ := include["names"].([]any)
	enabled := map[string]bool{}
	for _, name := range processDefaults {
		enabled[name] = true
	}
	metrics, _ := process["metrics"].(map[string]any)
	for name, v := range metrics {
		block, _ := v.(map[string]any)
		enabled[name] = block["enabled"] == true
	}

	perProcess := 0
	for name, on := range enabled {
		if !on {
			continue
		}
		n, known := seriesPerProcess[name]
		if !known {
			t.Errorf("the metric %s is on and has no series count in this test", name)
		}
		perProcess += n
	}

	if series := perProcess * len(names); series >= 50 {
		t.Errorf("%d names with %d series each give %d series, want fewer than 50", len(names), perProcess, series)
	}
	if enabled["process.disk.io"] {
		t.Error("process.disk.io is on; macOS does not give it and every process would log an error")
	}
}

func TestSample_ProcessScraper_IsInTheMetricsPipeline(t *testing.T) {
	receivers, _ := sampleSub(t, "service::pipelines::metrics").ToStringMap()["receivers"].([]any)

	if !slices.Contains(receivers, any(processReceiver)) {
		t.Errorf("the metrics pipeline receivers = %v, want %s", receivers, processReceiver)
	}
}

func TestDocs_ProcessMetricsSaysItNeedsRoot(t *testing.T) {
	raw, err := os.ReadFile("../../docs/macos-edge.md")
	if err != nil {
		t.Fatal(err)
	}
	doc := string(raw)

	for _, want := range []string{"process scraper", "needs root", "process.cpu.time", "fewer than 50"} {
		if !strings.Contains(doc, want) {
			t.Errorf("docs/macos-edge.md lacks %q", want)
		}
	}
}
