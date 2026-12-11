// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// cspell:ignore macos
package macosdiag

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/open-telemetry/opentelemetry-collector-contrib/receiver/filelogreceiver"
	"go.opentelemetry.io/collector/confmap"
	"gopkg.in/yaml.v3"
)

const sampleFile = "../configs/macos-edge.yaml"

func loadSample(t *testing.T) *confmap.Conf {
	t.Helper()
	raw, err := os.ReadFile(sampleFile)
	if err != nil {
		t.Fatalf("read sample config: %v", err)
	}
	var tree map[string]any
	if err := yaml.Unmarshal(raw, &tree); err != nil {
		t.Fatalf("parse sample config: %v", err)
	}
	return confmap.NewFromStringMap(tree)
}

func sampleSub(t *testing.T, path string) *confmap.Conf {
	t.Helper()
	sub, err := loadSample(t).Sub(path)
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return sub
}

func sampleBlock(t *testing.T, id string) map[string]any {
	t.Helper()
	return sampleSub(t, "receivers::"+id).ToStringMap()
}

func unifiedPredicate(t *testing.T) string {
	t.Helper()
	predicate, _ := sampleBlock(t, "macos_log_stream")["predicate"].(string)
	return strings.Join(strings.Fields(predicate), " ")
}

func TestSample_UnifiedLog_HasTheReceiverOneHourAgeAndStorage(t *testing.T) {
	block := sampleBlock(t, "macos_log_stream")

	if got := block["max_log_age"]; got != "1h" {
		t.Errorf("max_log_age = %v, want 1h", got)
	}
	if got := block["storage"]; got != "file_storage" {
		t.Errorf("storage = %v, want file_storage", got)
	}
	receivers, _ := sampleSub(t, "service::pipelines::logs/macos_unified").ToStringMap()["receivers"].([]any)
	if !slices.Contains(receivers, any("macos_log_stream")) {
		t.Errorf("the unified log pipeline receivers = %v, want macos_log_stream", receivers)
	}
}

func TestSample_UnifiedLog_KeepsFaultsErrorsAndTheCrashReporter(t *testing.T) {
	kept, _, found := strings.Cut(unifiedPredicate(t), " AND NOT (")
	if !found {
		t.Fatalf("predicate %q has no NOT clause", unifiedPredicate(t))
	}
	want := "(messageType == 'fault' OR messageType == 'error' OR subsystem == 'com.apple.CrashReporter' OR process == 'ReportCrash')"
	if kept != want {
		t.Errorf("kept clause = %q, want %q", kept, want)
	}
}

// orTerms splits the body of the NOT group at its top-level OR, skipping quoted text and nested parentheses.
// It fails when the parentheses or quotes do not balance, so nothing can follow the group.
func orTerms(t *testing.T, body string) []string {
	t.Helper()
	var terms []string
	depth, start, quoted := 0, 0, false
	for i := 0; i < len(body); i++ {
		switch c := body[i]; {
		case c == '\'':
			quoted = !quoted
		case quoted:
		case c == '(':
			depth++
		case c == ')':
			if depth--; depth < 0 {
				t.Fatalf("the NOT group closes before the end of the predicate: %q", body)
			}
		case depth == 0 && strings.HasPrefix(body[i:], " OR "):
			terms = append(terms, strings.TrimSpace(body[start:i]))
			start = i + len(" OR ")
		}
	}
	if depth != 0 || quoted {
		t.Fatalf("unbalanced parentheses or quotes in %q", body)
	}
	return append(terms, strings.TrimSpace(body[start:]))
}

func TestSample_UnifiedLog_ExcludesExactlyTheNoiseSourcesInOrder(t *testing.T) {
	_, noise, _ := strings.Cut(unifiedPredicate(t), " AND NOT (")
	body, closed := strings.CutSuffix(noise, ")")
	if !closed {
		t.Fatalf("NOT group %q is not closed at the end of the predicate", noise)
	}
	want := []string{
		"eventMessage CONTAINS 'Sandbox: logd_helper'",
		"subsystem BEGINSWITH 'com.apple.Biome'",
		"(process == 'imagent' AND (subsystem == 'com.apple.coredata' OR subsystem BEGINSWITH 'com.apple.contacts'))",
		"eventMessage CONTAINS 'FileIDTreeGetAndLockVolumeEntryFromIndex'",
		"(process == 'syspolicyd' AND eventMessage BEGINSWITH 'failed to call driver')",
		"(process == 'runningboardd' AND eventMessage BEGINSWITH 'memorystatus_control error')",
		"(process == 'runningboardd' AND eventMessage CONTAINS 'Google Drive')",
		"eventMessage CONTAINS '/Volumes/.timemachine'",
		"eventMessage CONTAINS 'uncommitted CATransaction'",
		"eventMessage CONTAINS 'markAllLayersVolatile'",
		"(process == 'syspolicyd' AND eventMessage CONTAINS 'Receive failed')",
		"(process == 'SetappAgent' AND eventMessage CONTAINS 'remove_input_handler')",
	}
	got := orTerms(t, strings.TrimSpace(body))
	if !slices.Equal(got, want) {
		t.Errorf("exclusions:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestSample_UnifiedLog_KeepsSignatureAndInvalidWindowRecords(t *testing.T) {
	predicate := unifiedPredicate(t)

	for _, banned := range []string{"DetachedSignatures", "cannot open file at line", "SetWindowConstraints"} {
		if strings.Contains(predicate, banned) {
			t.Errorf("the predicate names %q, so those records would be dropped", banned)
		}
	}
}

func TestSample_HostMetrics_ListTheDarwinScrapersAtTheUsualInterval(t *testing.T) {
	for id, want := range map[string][]string{
		"host_metrics":            {"cpu", "memory", "paging", "load", "processes", "disk", "network"},
		"host_metrics/filesystem": {"filesystem"},
	} {
		block := sampleBlock(t, id)
		scrapers, _ := block["scrapers"].(map[string]any)
		for _, name := range want {
			if _, ok := scrapers[name]; !ok {
				t.Errorf("%s: scraper %s missing", id, name)
			}
		}
	}
	d, err := time.ParseDuration(sampleBlock(t, "host_metrics")["collection_interval"].(string))
	if err != nil || d != 60*time.Second {
		t.Errorf("collection_interval = %v (%v), want the usual edge interval 60s", d, err)
	}
	detectors, _ := sampleSub(t, "processors::resource_detection").ToStringMap()["detectors"].([]any)
	if !slices.Contains(detectors, any("system")) {
		t.Errorf("resource_detection detectors = %v, want system for host.name", detectors)
	}
}

func TestSample_CollectorLog_IsWarn(t *testing.T) {
	logs := sampleSub(t, "service::telemetry::logs").ToStringMap()

	if got := logs["level"]; got != "warn" {
		t.Errorf("service.telemetry.logs.level = %v, want warn", got)
	}
}

func TestSample_ReportReader_KeepsAFileAsOneEntryUntilItIsQuiet(t *testing.T) {
	block := sampleBlock(t, "file_log/macos_diag")

	if got := block["force_flush_period"]; got != "5s" {
		t.Errorf("force_flush_period = %v, want 5s", got)
	}
	ml, _ := block["multiline"].(map[string]any)
	if ml["line_start_pattern"] == nil {
		t.Error("multiline.line_start_pattern is not set: a report would be one record per line")
	}
	include, _ := block["include"].([]any)
	for _, want := range []string{"/Users/*/Library/Logs/DiagnosticReports/", "/Library/Logs/DiagnosticReports/"} {
		found := false
		for _, g := range include {
			found = found || strings.HasPrefix(g.(string), want)
		}
		if !found {
			t.Errorf("include has no glob under %s: %v", want, include)
		}
	}
	const bridge = "/Library/Logs/DiagnosticReports/ProxiedDevice-Bridge/*.ips"
	if !slices.Contains(include, any(bridge)) {
		t.Errorf("include has no %s: %v", bridge, include)
	}
	for _, g := range include {
		if g.(string) == bridge {
			continue
		}
		for _, ext := range []string{"ips", "diag", "panic", "crash"} {
			if !strings.Contains(g.(string), ext) {
				t.Errorf("%s lacks .%s", g, ext)
			}
		}
	}
}

func TestSample_TCPState_IsInTheMetricsPipeline(t *testing.T) {
	block := sampleBlock(t, "tcpstate")
	if got := block["collection_interval"]; got != "60s" {
		t.Errorf("tcpstate collection_interval = %v, want 60s", got)
	}
	receivers, _ := sampleSub(t, "service::pipelines::metrics").ToStringMap()["receivers"].([]any)
	if !slices.Contains(receivers, any("tcpstate")) {
		t.Errorf("the metrics pipeline receivers = %v, want tcpstate", receivers)
	}
}

func TestSample_Thermal_ScrapesEveryFifteenSecondsInTheMetricsPipeline(t *testing.T) {
	block := sampleBlock(t, "macthermal")
	if got := block["collection_interval"]; got != "15s" {
		t.Errorf("macthermal collection_interval = %v, want 15s", got)
	}
	receivers, _ := sampleSub(t, "service::pipelines::metrics").ToStringMap()["receivers"].([]any)
	if !slices.Contains(receivers, any("macthermal")) {
		t.Errorf("the metrics pipeline receivers = %v, want macthermal", receivers)
	}
	processors, _ := sampleSub(t, "service::pipelines::metrics").ToStringMap()["processors"].([]any)
	if !slices.Contains(processors, any("resource_detection")) {
		t.Errorf("the metrics pipeline processors = %v, want resource_detection for host.name", processors)
	}
}

func TestSample_Heartbeat_HasItsOwnMetricsPipeline(t *testing.T) {
	block := sampleBlock(t, "heartbeat")
	if got := block["collection_interval"]; got != "60s" {
		t.Errorf("heartbeat collection_interval = %v, want 60s", got)
	}
	pipeline := sampleSub(t, "service::pipelines::metrics/heartbeat").ToStringMap()
	if receivers, _ := pipeline["receivers"].([]any); !slices.Equal(receivers, []any{"heartbeat"}) {
		t.Errorf("the heartbeat pipeline receivers = %v, want [heartbeat]", receivers)
	}
	main := sampleSub(t, "service::pipelines::metrics").ToStringMap()
	for _, key := range []string{"processors", "exporters"} {
		if got, want := pipeline[key], main[key]; !slices.Equal(got.([]any), want.([]any)) {
			t.Errorf("the heartbeat pipeline %s = %v, want %v", key, got, want)
		}
	}
}

func TestSample_MemoryPressure_IsInTheMetricsPipelineAndUtilizationIsOff(t *testing.T) {
	block := sampleBlock(t, "macmempressure")
	if got := block["collection_interval"]; got != "60s" {
		t.Errorf("macmempressure collection_interval = %v, want 60s", got)
	}
	receivers, _ := sampleSub(t, "service::pipelines::metrics").ToStringMap()["receivers"].([]any)
	if !slices.Contains(receivers, any("macmempressure")) {
		t.Errorf("the metrics pipeline receivers = %v, want macmempressure", receivers)
	}

	memory, _ := sampleBlock(t, "host_metrics")["scrapers"].(map[string]any)["memory"].(map[string]any)
	metrics, _ := memory["metrics"].(map[string]any)
	util, _ := metrics["system.memory.utilization"].(map[string]any)
	if enabled, ok := util["enabled"].(bool); !ok || enabled {
		t.Errorf("system.memory.utilization enabled = %v, want false on the Mac", util["enabled"])
	}
}

// The deprecated alias of the receiver type makes the collector warn at start.
func TestSample_ReportReader_UsesTheCurrentReceiverTypeName(t *testing.T) {
	id := filelogreceiver.NewFactory().Type().String() + "/macos_diag"
	if id != "file_log/macos_diag" {
		t.Fatalf("receiver id = %s, want file_log/macos_diag", id)
	}
	for key := range sampleSub(t, "receivers").ToStringMap() {
		if key == "filelog" || strings.HasPrefix(key, "filelog/") {
			t.Errorf("receiver %s uses the deprecated type name", key)
		}
	}
	receivers, _ := sampleSub(t, "service::pipelines::logs/macos_diag").ToStringMap()["receivers"].([]any)
	if !slices.Equal(receivers, []any{id}) {
		t.Errorf("the report pipeline receivers = %v, want %s", receivers, id)
	}
}

// The sample block loads into the real file_log receiver config and passes its Validate; the folder of
// the Bridge OS reports is among the include paths that result. A missing or malformed include fails here.
func TestSample_ReportReader_LoadsIntoTheFilelogConfigAndValidates(t *testing.T) {
	factory := filelogreceiver.NewFactory()
	cfg := factory.CreateDefaultConfig()
	if err := sampleSub(t, "receivers::file_log/macos_diag").Unmarshal(cfg); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if err := confmap.Validate(cfg); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	raw := confmap.New()
	if err := raw.Marshal(cfg); err != nil {
		t.Fatalf("marshal: %v", err)
	}
	include, _ := raw.ToStringMap()["include"].([]any)
	if !slices.Contains(include, any("/Library/Logs/DiagnosticReports/ProxiedDevice-Bridge/*.ips")) {
		t.Errorf("include = %v, want the Bridge OS folder", include)
	}
}

func TestSample_HostName_TriesTheCanonicalNameBeforeTheOSName(t *testing.T) {
	sources, _ := sampleSub(t, "processors::resource_detection::system").ToStringMap()["hostname_sources"].([]any)

	if len(sources) != 2 || sources[0] != "cname" || sources[1] != "os" {
		t.Errorf("hostname_sources = %v, want [cname os]", sources)
	}
}

func TestSample_Batch_EndsEveryPipelineBeforeTheQueue(t *testing.T) {
	batch := sampleSub(t, "processors::batch").ToStringMap()
	if batch["timeout"] != "10s" || batch["send_batch_size"] != 512 {
		t.Errorf("batch = %v, want timeout 10s and send_batch_size 512", batch)
	}
	for _, id := range []string{"metrics", "metrics/heartbeat", "metrics/macos_boot", "logs/macos_diag", "logs/macos_unified", "logs/macos_boot"} {
		processors, _ := sampleSub(t, "service::pipelines::"+id).ToStringMap()["processors"].([]any)
		if len(processors) == 0 || processors[len(processors)-1] != "batch" {
			t.Errorf("pipeline %s processors = %v, want batch last", id, processors)
		}
	}
}

func TestSample_Boot_FeedsItsOwnMetricsAndLogsPipelines(t *testing.T) {
	if !loadSample(t).IsSet("receivers::macboot") {
		t.Error("the sample has no macboot receiver")
	}
	for _, id := range []string{"metrics/macos_boot", "logs/macos_boot"} {
		pipeline := sampleSub(t, "service::pipelines::"+id).ToStringMap()
		receivers, _ := pipeline["receivers"].([]any)
		if len(receivers) != 1 || receivers[0] != "macboot" {
			t.Errorf("%s receivers = %v, want [macboot]", id, receivers)
		}
		exporters, _ := pipeline["exporters"].([]any)
		if !slices.Contains(exporters, any("otlp_http")) {
			t.Errorf("%s exporters = %v, want otlp_http", id, exporters)
		}
	}
}
