// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package filelogage

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/open-telemetry/opentelemetry-collector-contrib/extension/storage/filestorage"
	"github.com/open-telemetry/opentelemetry-collector-contrib/receiver/filelogreceiver"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/confmap"
	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.opentelemetry.io/collector/extension/extensiontest"
	"go.opentelemetry.io/collector/receiver/receivertest"
)

// The sample polls every 10 s and skips files older than 48 h. A test cannot wait that long, so
// it keeps the sample's ratios and shrinks both durations.
const (
	testPoll = 20 * time.Millisecond
	testAge  = 2 * time.Second

	// The new line comes 1.5 times the age filter after the last write: past the filter, and
	// inside the time the archive keeps offsets (as long as the filter, from three polls after
	// the file is dropped).
	idleAfter = testAge * 3 / 2

	// Every wait polls its condition and gives up after waitCap; extrasGrace is the time a test
	// watches for a record that should not come.
	waitCap     = 5 * time.Second
	waitStep    = 5 * time.Millisecond
	extrasGrace = 10 * testPoll

	lineOne   = "2026-11-20T00:00:01+00:00: starting task"
	lineTwo   = "2026-11-20T00:00:02+00:00: processed 50%"
	lineThree = "2026-11-22T00:00:03+00:00: TASK OK"
)

// storageHost serves the file_storage extension the receiver asks for by ID.
type storageHost struct {
	component.Host
	extensions map[component.ID]component.Component
}

func (h storageHost) GetExtensions() map[component.ID]component.Component { return h.extensions }

type run struct {
	storage component.Component
	storeID component.ID
	host    storageHost
	sink    *consumertest.LogsSink
	logPath string
}

// scaledBlock is the sample's block with the paths and durations of a test: the archive keeps the
// same share of the age filter as in the sample, unless archive is false.
func scaledBlock(t *testing.T, logPath string, storeID component.ID, archive bool) map[string]any {
	t.Helper()
	block := sampleBlock(t, "filelog/pbs_tasks")
	sampleAge := duration(t, block, "exclude_older_than")
	samplePoll := duration(t, block, "poll_interval")
	keptShare := float64(block["polls_to_archive"].(int)) * float64(samplePoll) / float64(sampleAge)

	block["include"] = []any{logPath}
	block["start_at"] = "beginning"
	block["storage"] = storeID.String()
	block["poll_interval"] = testPoll.String()
	block["exclude_older_than"] = testAge.String()
	if archive {
		block["polls_to_archive"] = int(math.Ceil(keptShare * float64(testAge) / float64(testPoll)))
	} else {
		delete(block, "polls_to_archive")
	}
	return block
}

func newRun(t *testing.T) *run {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()

	factory := filestorage.NewFactory()
	cfg := factory.CreateDefaultConfig().(*filestorage.Config)
	cfg.Directory = filepath.Join(dir, "state")
	if err := os.MkdirAll(cfg.Directory, 0o700); err != nil {
		t.Fatalf("create %s: %v", cfg.Directory, err)
	}
	storage, err := factory.Create(ctx, extensiontest.NewNopSettings(factory.Type()), cfg)
	if err != nil {
		t.Fatalf("create file_storage: %v", err)
	}
	r := &run{storage: storage, storeID: component.NewID(factory.Type()), sink: new(consumertest.LogsSink)}
	r.host = storageHost{Host: componenttest.NewNopHost(), extensions: map[component.ID]component.Component{r.storeID: storage}}
	if err := storage.Start(ctx, r.host); err != nil {
		t.Fatalf("start file_storage: %v", err)
	}
	t.Cleanup(func() { _ = storage.Shutdown(ctx) })

	r.logPath = filepath.Join(dir, "UPID:node1:0001A2B3:0C0D0E0F:65F1A2B3:65F1A2C0:backup:data:root@pam:")
	if err := os.WriteFile(r.logPath, []byte(lineOne+"\n"+lineTwo+"\n"), 0o600); err != nil {
		t.Fatalf("write %s: %v", r.logPath, err)
	}
	return r
}

// start runs the receiver on the scaled sample block. A restart needs the same receiver ID to
// find its offsets, so the ID is fixed.
func (r *run) start(t *testing.T, archive bool) component.Component {
	t.Helper()
	return r.startBlock(t, scaledBlock(t, r.logPath, r.storeID, archive))
}

func (r *run) startBlock(t *testing.T, block map[string]any) component.Component {
	t.Helper()
	factory := filelogreceiver.NewFactory()
	cfg := factory.CreateDefaultConfig()
	if err := confmap.NewFromStringMap(block).Unmarshal(cfg); err != nil {
		t.Fatalf("unmarshal filelog block: %v", err)
	}
	set := receivertest.NewNopSettings(factory.Type())
	set.ID = component.NewIDWithName(factory.Type(), "pbs_tasks")
	recv, err := factory.CreateLogs(context.Background(), set, cfg, r.sink)
	if err != nil {
		t.Fatalf("create filelog: %v", err)
	}
	if err := recv.Start(context.Background(), r.host); err != nil {
		t.Fatalf("start filelog: %v", err)
	}
	return recv
}

func (r *run) appendLine(t *testing.T, line string) {
	t.Helper()
	f, err := os.OpenFile(r.logPath, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatalf("open %s: %v", r.logPath, err)
	}
	defer func() { _ = f.Close() }()
	if _, err := f.WriteString(line + "\n"); err != nil {
		t.Fatalf("append %s: %v", r.logPath, err)
	}
}

func (r *run) bodies() []string {
	var out []string
	for _, batch := range r.sink.AllLogs() {
		for ri := 0; ri < batch.ResourceLogs().Len(); ri++ {
			scopes := batch.ResourceLogs().At(ri).ScopeLogs()
			for si := 0; si < scopes.Len(); si++ {
				records := scopes.At(si).LogRecords()
				for i := 0; i < records.Len(); i++ {
					out = append(out, records.At(i).Body().Str())
				}
			}
		}
	}
	return out
}

func wantBodies(t *testing.T, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("records = %q, want %q", got, want)
	}
}

// waitUntil polls cond until it holds and fails the test when it does not within waitCap.
func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(waitCap)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(waitStep)
	}
}

// waitBodies waits for n records and names the records seen when they do not come.
func (r *run) waitBodies(t *testing.T, what string, n int) {
	t.Helper()
	deadline := time.Now().Add(waitCap)
	for len(r.bodies()) < n {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s: %d records %q, idle %v", what, len(r.bodies()), r.bodies(), r.idle(t))
		}
		time.Sleep(waitStep)
	}
}

// waitFirstRead waits for the two first lines. The age filter counts from the last write, and a slow
// start must not use it up before the first poll, so the file's time is renewed until the lines are read.
func (r *run) waitFirstRead(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(waitCap)
	for len(r.bodies()) < 2 {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for the first two lines: %d records %q", len(r.bodies()), r.bodies())
		}
		touch(t, r.logPath)
		time.Sleep(waitStep)
	}
}

// idle is the time since the last write to the file.
func (r *run) idle(t *testing.T) time.Duration {
	t.Helper()
	info, err := os.Stat(r.logPath)
	if err != nil {
		t.Fatalf("stat %s: %v", r.logPath, err)
	}
	return time.Since(info.ModTime())
}

// idleThenAppend reads the file, lets it go idle past the age filter, appends a line and waits for
// want records. restart stops the receiver during the idle time and starts a new one.
func idleThenAppend(t *testing.T, archive, restart bool, want int) []string {
	t.Helper()
	r := newRun(t)
	recv := r.start(t, archive)
	r.waitFirstRead(t)
	wantBodies(t, r.bodies(), lineOne, lineTwo)

	waitUntil(t, "the file to pass the age filter", func() bool { return r.idle(t) >= idleAfter })
	if restart {
		if err := recv.Shutdown(context.Background()); err != nil {
			t.Fatalf("shutdown filelog: %v", err)
		}
		recv = r.start(t, archive)
	}

	r.appendLine(t, lineThree)
	r.waitBodies(t, "the new line", want)
	time.Sleep(extrasGrace)
	if err := recv.Shutdown(context.Background()); err != nil {
		t.Errorf("shutdown filelog: %v", err)
	}
	return r.bodies()
}

func TestIdleFile_WithArchiveIsReadFromItsSavedOffset(t *testing.T) {
	got := idleThenAppend(t, true, false, 3)

	wantBodies(t, got, lineOne, lineTwo, lineThree)
}

func TestIdleFile_WithArchiveSurvivesARestartWhileIdle(t *testing.T) {
	got := idleThenAppend(t, true, true, 3)

	wantBodies(t, got, lineOne, lineTwo, lineThree)
}

// Without polls_to_archive the receiver forgets a file three polls after the age filter hides it,
// and file_storage alone does not change that: the file is read again from the start.
func TestIdleFile_WithoutArchiveIsReadAgainFromTheStart(t *testing.T) {
	got := idleThenAppend(t, false, false, 5)

	wantBodies(t, got, lineOne, lineTwo, lineOne, lineTwo, lineThree)
}
