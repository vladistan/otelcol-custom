// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// cspell:ignore macos macosdiag
package macosdiag

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/open-telemetry/opentelemetry-collector-contrib/receiver/filelogreceiver"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/confmap"
	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/receiver/receivertest"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	"github.com/vladistan/otelcol-custom/processor/logshapeprocessor"
	"github.com/vladistan/otelcol-custom/processor/sourcetagprocessor"
	"github.com/vladistan/otelcol-custom/test/ottlparity"
)

// The reports under testdata are INVENTED: the layout of a macOS crash report with made-up names, ids,
// addresses and times. No text of a real report is used.

const (
	// The sample flushes a quiet file after 5 s and polls every 10 s; a test cannot wait that long, so
	// it keeps the pattern and shrinks both.
	testPoll  = 20 * time.Millisecond
	testFlush = 400 * time.Millisecond
	waitFor   = 5 * time.Second
	diagPath  = "Library/Logs/DiagnosticReports"
)

const bridgeFixture = "invented-Bridge.ips"

var fixtures = []string{"invented-ExampleApp.ips", "invented-ExampleApp.crash", "invented-ExampleApp.diag", "invented-Kernel.panic"}

func TestFixtures_AreMarkedInvented(t *testing.T) {
	entries, err := os.ReadDir("testdata")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), "invented-") {
			t.Errorf("%s: a report fixture must be named invented-*", e.Name())
		}
	}
	if len(entries) != len(fixtures)+2 {
		t.Errorf("testdata has %d files, want %d reports, %s and %s", len(entries), len(fixtures), bridgeFixture, unifiedFixture)
	}
}

// sink collects what the receiver sends.
type sink struct {
	*consumertest.LogsSink
}

func (s sink) records() []plog.LogRecord {
	var out []plog.LogRecord
	for _, batch := range s.AllLogs() {
		for ri := 0; ri < batch.ResourceLogs().Len(); ri++ {
			scopes := batch.ResourceLogs().At(ri).ScopeLogs()
			for si := 0; si < scopes.Len(); si++ {
				for i := 0; i < scopes.At(si).LogRecords().Len(); i++ {
					out = append(out, scopes.At(si).LogRecords().At(i))
				}
			}
		}
	}
	return out
}

func (s sink) waitFor(t *testing.T, n int) {
	t.Helper()
	deadline := time.Now().Add(waitFor)
	for len(s.records()) < n {
		if time.Now().After(deadline) {
			t.Fatalf("got %d records, want %d", len(s.records()), n)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// startReceiver runs the sample's file_log block on the given report folders, with the poll interval and
// the flush period shrunk. It returns the sink and the warnings the receiver logged.
func startReceiver(t *testing.T, folders ...string) (sink, *observer.ObservedLogs) {
	t.Helper()
	include := make([]any, 0, len(folders))
	for _, f := range folders {
		include = append(include, f+"/*.{ips,diag,panic,crash}")
	}
	return startReceiverWith(t, include)
}

// startReceiverWith is startReceiver with the include globs given as they are.
func startReceiverWith(t *testing.T, include []any) (sink, *observer.ObservedLogs) {
	t.Helper()
	block := sampleBlock(t, "file_log/macos_diag")
	block["include"] = include
	block["poll_interval"] = testPoll.String()
	block["force_flush_period"] = testFlush.String()
	delete(block, "storage")

	factory := filelogreceiver.NewFactory()
	cfg := factory.CreateDefaultConfig()
	if err := confmap.NewFromStringMap(block).Unmarshal(cfg); err != nil {
		t.Fatalf("unmarshal filelog block: %v", err)
	}
	core, logs := observer.New(zapcore.ErrorLevel)
	set := receivertest.NewNopSettings(factory.Type())
	set.Logger = zap.New(core)
	out := sink{new(consumertest.LogsSink)}
	recv, err := factory.CreateLogs(context.Background(), set, cfg, out)
	if err != nil {
		t.Fatalf("create filelog: %v", err)
	}
	if err := recv.Start(context.Background(), componenttest.NewNopHost()); err != nil {
		t.Fatalf("start filelog: %v", err)
	}
	t.Cleanup(func() { _ = recv.Shutdown(context.Background()) })
	return out, logs
}

func reportDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), diagPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func copyFixture(t *testing.T, name, dir string) string {
	t.Helper()
	dst := filepath.Join(dir, name)
	if err := os.WriteFile(dst, readFixture(t, name), 0o644); err != nil {
		t.Fatal(err)
	}
	return dst
}

// shape runs the records through the sample's sourcetag and logshape blocks.
func shape(t *testing.T, in plog.Logs) plog.Logs {
	t.Helper()
	tag := sourcetagprocessor.NewFactory()
	tagCfg := tag.CreateDefaultConfig()
	if err := sampleSub(t, "processors::sourcetag/macos_diag").Unmarshal(tagCfg); err != nil {
		t.Fatal(err)
	}
	shapeF := logshapeprocessor.NewFactory()
	shapeCfg := shapeF.CreateDefaultConfig()
	if err := sampleSub(t, "processors::logshape/macos_diag").Unmarshal(shapeCfg); err != nil {
		t.Fatal(err)
	}
	mid, err := ottlparity.ComponentLogs(tag, tagCfg)(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	out, err := ottlparity.ComponentLogs(shapeF, shapeCfg)(context.Background(), mid)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func (s sink) shaped(t *testing.T) []plog.LogRecord {
	t.Helper()
	merged := plog.NewLogs()
	for _, b := range s.AllLogs() {
		b.CopyTo(merged)
	}
	out := shape(t, merged)
	var recs []plog.LogRecord
	for ri := 0; ri < out.ResourceLogs().Len(); ri++ {
		scopes := out.ResourceLogs().At(ri).ScopeLogs()
		for si := 0; si < scopes.Len(); si++ {
			for i := 0; i < scopes.At(si).LogRecords().Len(); i++ {
				recs = append(recs, scopes.At(si).LogRecords().At(i))
			}
		}
	}
	return recs
}

func TestReports_EachFile_GivesOneRecordWithTheWholeText(t *testing.T) {
	dir := reportDir(t)
	out, _ := startReceiver(t, dir)
	want := map[string]string{}
	for _, name := range fixtures {
		copyFixture(t, name, dir)
		want[name] = strings.TrimRight(string(readFixture(t, name)), "\n")
	}

	out.waitFor(t, len(fixtures))
	time.Sleep(3 * testFlush)

	recs := out.records()
	if len(recs) != len(fixtures) {
		t.Fatalf("got %d records, want one per file (%d)", len(recs), len(fixtures))
	}
	for _, r := range recs {
		name, _ := r.Attributes().Get("log.file.name")
		if got := strings.TrimRight(r.Body().Str(), "\n"); got != want[name.Str()] {
			t.Errorf("%s: body = %q, want the whole report", name.Str(), got)
		}
	}
}

func TestReports_ThroughSourcetagAndLogshape_GiveTheShortSummaryAndMacosDiagSource(t *testing.T) {
	dir := reportDir(t)
	out, _ := startReceiver(t, dir)
	for _, name := range fixtures {
		copyFixture(t, name, dir)
	}
	out.waitFor(t, len(fixtures))

	wants := map[string]string{
		"invented-ExampleApp.ips":   "ExampleApp bug_type 309, macOS 14.5 (23F79), 2026-11-30 10:15:02.00 -0500: EXC_BAD_ACCESS (SIGSEGV)",
		"invented-ExampleApp.crash": "ExampleApp crash, macOS 14.5 (23F79), 2026-11-30 10:15:02.123 -0500: EXC_BAD_ACCESS (SIGSEGV)",
		"invented-ExampleApp.diag":  "ExampleApp diag, macOS 14.5 (Build 23F79), 2026-11-30 10:20:00.000 -0500: cpu usage",
		"invented-Kernel.panic":     "kernel panic, OS 23F79, 2026-11-30 10:25:00.000 -0500: Example kernel trap at 0x0000000000000000, type 14=page fault",
	}
	recs := out.shaped(t)
	if len(recs) != len(fixtures) {
		t.Fatalf("got %d records", len(recs))
	}
	for _, r := range recs {
		name, _ := r.Attributes().Get("log.file.name")
		if src, _ := r.Attributes().Get("log.source"); src.Str() != "macos.diag" {
			t.Errorf("%s: log.source = %q", name.Str(), src.Str())
		}
		if r.Body().Str() != wants[name.Str()] {
			t.Errorf("%s: body = %q, want %q", name.Str(), r.Body().Str(), wants[name.Str()])
		}
	}
}

func TestReports_HalfWrittenFile_GivesNoRecordUntilItIsQuiet(t *testing.T) {
	dir := reportDir(t)
	out, _ := startReceiver(t, dir)
	raw := readFixture(t, "invented-ExampleApp.crash")
	path := filepath.Join(dir, "invented-ExampleApp.crash")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	half := len(raw) / 2

	if _, err := f.Write(raw[:half]); err != nil {
		t.Fatal(err)
	}
	time.Sleep(testFlush / 2)
	if n := len(out.records()); n != 0 {
		t.Fatalf("%d records while the file is still being written", n)
	}
	if _, err := f.Write(raw[half:]); err != nil {
		t.Fatal(err)
	}

	out.waitFor(t, 1)
	time.Sleep(3 * testFlush)
	recs := out.records()
	if len(recs) != 1 {
		t.Fatalf("got %d records, want 1", len(recs))
	}
	if got, want := strings.TrimRight(recs[0].Body().Str(), "\n"), strings.TrimRight(string(raw), "\n"); got != want {
		t.Fatalf("body = %q, want the whole report", got)
	}
}

func TestReports_FileRewrittenInPlace_GivesOneNewRecordNotOnePerPoll(t *testing.T) {
	dir := reportDir(t)
	out, _ := startReceiver(t, dir)
	path := copyFixture(t, "invented-ExampleApp.crash", dir)
	out.waitFor(t, 1)
	rewritten := strings.Replace(string(readFixture(t, "invented-ExampleApp.crash")), "ExampleApp [1234]", "ExampleApp [5678]", 1)

	if err := os.WriteFile(path, []byte(rewritten), 0o644); err != nil {
		t.Fatal(err)
	}

	out.waitFor(t, 2)
	time.Sleep(10 * testFlush)
	recs := out.records()
	if len(recs) != 2 {
		t.Fatalf("got %d records after the rewrite, want 2", len(recs))
	}
	if !strings.Contains(recs[1].Body().Str(), "[5678]") {
		t.Errorf("second record = %q", recs[1].Body().Str())
	}
}

// The receiver logs nothing at any level for the unreadable folder (checked at debug level), so the
// launcher gives the warning; this test proves the other folder is still read without an error.
func TestReports_UnreadableFolder_TheOtherFolderIsStillRead(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a folder with no permission bits")
	}
	good, bad := reportDir(t), reportDir(t)
	copyFixture(t, "invented-ExampleApp.crash", bad)
	if err := os.Chmod(bad, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(bad, 0o755) })
	out, logs := startReceiver(t, bad, good)
	copyFixture(t, "invented-ExampleApp.ips", good)

	out.waitFor(t, 1)
	time.Sleep(10 * testFlush)

	if n := len(out.records()); n != 1 {
		t.Fatalf("got %d records, want the one of the readable folder", n)
	}
	if n := logs.FilterLevelExact(zapcore.ErrorLevel).Len(); n != 0 {
		t.Errorf("%d error entries for an unreadable folder", n)
	}
}

func TestReports_BridgePanicFile_GivesThePanicAttributesAndMacosDiagSource(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, diagPath, "ProxiedDevice-Bridge")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// The sample's own Bridge glob, rooted in the temp dir in place of "/".
	var include []any
	for _, g := range sampleBlock(t, "file_log/macos_diag")["include"].([]any) {
		if strings.HasSuffix(g.(string), "/ProxiedDevice-Bridge/*.ips") {
			include = append(include, root+g.(string))
		}
	}
	if len(include) != 1 {
		t.Fatalf("the sample include has %d Bridge globs, want 1", len(include))
	}
	out, _ := startReceiverWith(t, include)
	copyFixture(t, bridgeFixture, dir)
	out.waitFor(t, 1)

	recs := out.shaped(t)

	if len(recs) != 1 {
		t.Fatalf("got %d records", len(recs))
	}
	a := recs[0].Attributes()
	want := map[string]any{
		"log.source":          "macos.diag",
		"macos.panic.summary": "Panic(CPU 7, time 1000): NMIPI for unresponsive processor: TLB flush timeout, TLB state:0x0",
		"macos.panic.cpu":     int64(7),
		"macos.panic.kind":    "nmipi_tlb_flush_timeout",
	}
	for k, v := range want {
		if got, ok := a.Get(k); !ok || got.AsRaw() != v {
			t.Errorf("%s = %v (present %v), want %v", k, got.AsRaw(), ok, v)
		}
	}
}
