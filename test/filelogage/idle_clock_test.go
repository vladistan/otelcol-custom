// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// cspell:ignore synctest Chtimes
package filelogage

import (
	"os"
	"testing"
	"testing/synctest"
	"time"
)

// coarsePoll replaces the sample's 10 s poll: each poll reads the whole archive, so the sample's
// 17280 polls make a run over days too slow. The 48 h age filter and the 48 h archive stay.
const coarsePoll = 10 * time.Minute

// appendAfterIdle runs in a synctest bubble: pollers, age filter and test share one fake clock, so
// days pass without waiting. File times come from the disk, so the test sets them.
func appendAfterIdle(t *testing.T, idle time.Duration) []string {
	t.Helper()
	var got []string
	synctest.Test(t, func(t *testing.T) {
		r := newRun(t)
		touch(t, r.logPath)
		block := sampleBlock(t, "filelog/pbs_tasks")
		kept := time.Duration(block["polls_to_archive"].(int)) * duration(t, block, "poll_interval")
		block["include"] = []any{r.logPath}
		block["storage"] = r.storeID.String()
		block["poll_interval"] = coarsePoll.String()
		block["polls_to_archive"] = int(kept / coarsePoll)
		recv := r.startBlock(t, block)

		time.Sleep(idle)
		synctest.Wait()
		wantBodies(t, r.bodies())

		r.appendLine(t, lineThree)
		touch(t, r.logPath)
		time.Sleep(2 * coarsePoll)
		synctest.Wait()

		if err := recv.Shutdown(t.Context()); err != nil {
			t.Errorf("shutdown filelog: %v", err)
		}
		got = r.bodies()
	})
	return got
}

// touch sets the file's modification time to the clock of the bubble.
func touch(t *testing.T, path string) {
	t.Helper()
	now := time.Now()
	if err := os.Chtimes(path, now, now); err != nil {
		t.Fatalf("set the time of %s: %v", path, err)
	}
}

// The archive keeps an offset for polls_to_archive polls after the 48 h age filter drops the file,
// 96 h in all with the sample's values.
func TestIdleFile_WithArchiveWithin96HoursIsReadFromItsSavedOffset(t *testing.T) {
	for name, idle := range map[string]time.Duration{
		"past the age filter":  49 * time.Hour,
		"just inside the 96 h": 95 * time.Hour,
	} {
		t.Run(name, func(t *testing.T) {
			got := appendAfterIdle(t, idle)

			wantBodies(t, got, lineThree)
		})
	}
}

// start_at is end in the sample, yet a forgotten file counts as new and is read from the start.
func TestIdleFile_WithArchiveAfter96HoursIdleIsReadFromTheStart(t *testing.T) {
	got := appendAfterIdle(t, 97*time.Hour)

	wantBodies(t, got, lineOne, lineTwo, lineThree)
}
