// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// cspell:ignore macos
package macoslogstreamreceiver

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/consumer/consumererror"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/receiver/receivertest"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.uber.org/zap"
)

func TestStart_RunsOneStreamWithTheConfiguredPredicate(t *testing.T) {
	fx := newFixture(t, func(c *Config) { c.Predicate = "process == 'example'" })
	fx.start(t)

	child := fx.log.next(t)

	assert.Equal(t, []string{"stream", "--style", "ndjson", "--predicate", "process == 'example'"}, child.args)
	fx.log.none(t)
}

func TestStream_OneLineGivesOneRecordInTheUpstreamShape(t *testing.T) {
	fx := newFixture(t, nil)
	fx.start(t)
	at := time.Date(2026, 12, 2, 11, 59, 30, 123456000, time.UTC)
	raw := line(t, at, "invented message")

	fx.log.next(t).write(t, raw)

	record := fx.waitRecords(t, 1)[0]
	assert.Equal(t, raw, record.Body().Str())
	assert.Equal(t, at, record.Timestamp().AsTime())
	assert.Equal(t, testNow, record.ObservedTimestamp().AsTime())
	assert.Equal(t, "Error", record.SeverityText())
	assert.Equal(t, plog.SeverityNumberError, record.SeverityNumber())
	assert.Equal(t, map[string]any{"log.source": "macos.unified"}, record.Attributes().AsRaw())
}

func TestSeverity_FollowsTheMessageType(t *testing.T) {
	for word, want := range map[string]plog.SeverityNumber{
		"Fault": plog.SeverityNumberFatal, "Default": plog.SeverityNumberInfo, "Info": plog.SeverityNumberInfo,
		"Debug": plog.SeverityNumberDebug, "Other": plog.SeverityNumberUnspecified,
	} {
		assert.Equal(t, want, severityOf(word), word)
	}
}

func TestStream_HeaderAndMalformedLinesAreCountedAndSkipped(t *testing.T) {
	fx := newFixture(t, nil)
	fx.start(t)

	fx.log.next(t).write(t, headerLine, `{"timestamp": "2026-12-02`, `[1,2]`, "", line(t, testNow, "after"))

	fx.waitRecords(t, 1)
	fx.waitCounter(t, counterParseFailures, map[string]int64{reasonHeader: 1, reasonMalformed: 2})
	fx.waitCounter(t, counterLines, map[string]int64{"": 4})
	assert.Equal(t, 1, fx.sink.LogRecordCount())
}

func TestStream_ALineAboveTheCapIsCountedAndTheNextIsRead(t *testing.T) {
	fx := newFixture(t, func(c *Config) { c.MaxLineBytes = 1024 })
	fx.start(t)

	fx.log.next(t).write(t, line(t, testNow, strings.Repeat("x", 9000)), line(t, testNow, "short"))

	records := fx.waitRecords(t, 1)
	assert.Contains(t, records[0].Body().Str(), "short")
	fx.waitCounter(t, counterParseFailures, map[string]int64{reasonOversize: 1})
	assert.Equal(t, 1, fx.sink.LogRecordCount())
}

func TestStream_ADroppedNoticeAndALossEventAreCountedAndGiveNoRecord(t *testing.T) {
	fx := newFixture(t, nil)
	fx.start(t)

	fx.log.next(t).write(t, dropLine, `{"eventType":"lossEvent","timestamp":"2026-12-02 12:00:00.000001+0000"}`, line(t, testNow, "after"))

	fx.waitRecords(t, 1)
	fx.waitCounter(t, counterDropped, map[string]int64{"": 2})
	assert.Empty(t, fx.counter(counterParseFailures))
	assert.Equal(t, 1, fx.sink.LogRecordCount())
}

func TestRestart_DelaysDoubleUpToTheMaximum(t *testing.T) {
	fx := newFixture(t, func(c *Config) { c.RestartMaxDelay = 3 * time.Second })
	fx.start(t)

	var delays []time.Duration
	for range 4 {
		fx.log.next(t).exit()
		timer := fx.clock.nextTimer(t)
		delays = append(delays, timer.delay)
		fx.log.none(t)
		timer.fire <- testNow
	}

	fx.log.next(t)
	assert.Equal(t, []time.Duration{time.Second, 2 * time.Second, 3 * time.Second, 3 * time.Second}, delays)
	fx.waitCounter(t, counterRestarts, map[string]int64{"": 4})
}

func TestRestart_AChildThatLivedLongResetsTheDelay(t *testing.T) {
	fx := newFixture(t, nil)
	fx.start(t)
	fx.log.next(t).exit()
	fx.clock.nextTimer(t).fire <- testNow
	child := fx.log.next(t)

	fx.clock.advance(2 * time.Minute)
	child.exit()

	assert.Equal(t, time.Second, fx.clock.nextTimer(t).delay)
}

func TestRestart_AFailedStartIsRetriedWithBackoff(t *testing.T) {
	fx := newFixture(t, nil)
	fx.log.err = errors.New("invented start failure")
	fx.start(t)

	first := fx.clock.nextTimer(t)
	first.fire <- testNow

	assert.Equal(t, 2*time.Second, fx.clock.nextTimer(t).delay)
	assert.NotZero(t, fx.logged.FilterLevelExact(zap.WarnLevel).Len())
}

func TestBackfill_StartsAtThePersistedTime(t *testing.T) {
	fx := newFixture(t, nil)
	fx.persist(testNow.Add(-10 * time.Minute))
	fx.start(t)

	stream, show := startedPair(t, fx)

	assert.Equal(t, "stream", stream.args[0])
	assert.Equal(t, []string{"show", "--style", "ndjson", "--predicate", fx.receiver.cfg.Predicate, "--start", startArg(testNow.Add(-10 * time.Minute))}, show.args)
}

func TestBackfill_AnOldPersistedTimeStartsAtTheAgeLimit(t *testing.T) {
	fx := newFixture(t, nil)
	fx.persist(testNow.Add(-3 * time.Hour))
	fx.start(t)

	_, show := startedPair(t, fx)

	assert.Equal(t, startArg(testNow.Add(-time.Hour)), show.args[len(show.args)-1])
}

func TestBackfill_DoesNotRunWithoutAPersistedTimeOrWithNoAge(t *testing.T) {
	fx := newFixture(t, nil)
	fx.start(t)
	assert.Equal(t, "stream", fx.log.next(t).args[0])
	fx.log.none(t)

	off := newFixture(t, func(c *Config) { c.MaxLogAge = 0 })
	off.persist(testNow.Add(-time.Minute))
	off.start(t)
	assert.Equal(t, "stream", off.log.next(t).args[0])
	off.log.none(t)
}

func TestBackfill_AnEventFromBothSourcesGivesOneRecord(t *testing.T) {
	fx := newFixture(t, nil)
	since := testNow.Add(-10 * time.Minute)
	fx.persist(since)
	fx.start(t)
	stream, show := startedPair(t, fx)
	shared := line(t, testNow.Add(-time.Second), "shared")
	late := line(t, testNow.Add(-2*time.Second), "stream first")

	show.write(t, line(t, since, "already sent"), line(t, since.Add(time.Minute), "missed"), shared)
	fx.waitRecords(t, 2)
	stream.write(t, shared, late)
	fx.waitRecords(t, 3)
	show.write(t, late, finishLine)
	show.exit()
	fx.waitCounter(t, counterLines, map[string]int64{"": 7})

	var bodies []string
	for _, record := range fx.records() {
		bodies = append(bodies, record.Body().Str())
	}
	assert.Equal(t, []string{line(t, since.Add(time.Minute), "missed"), shared, late}, bodies)
	assert.Empty(t, fx.counter(counterParseFailures))
}

func TestStream_RepeatedLinesOfOneSourceAreKept(t *testing.T) {
	fx := newFixture(t, nil)
	fx.persist(testNow.Add(-time.Minute))
	fx.start(t)
	stream, _ := startedPair(t, fx)
	same := line(t, testNow, "twice")

	stream.write(t, same, same)

	fx.waitRecords(t, 2)
}

func TestRestart_BackfillsFromTheLastSeenEvent(t *testing.T) {
	fx := newFixture(t, nil)
	fx.start(t)
	child := fx.log.next(t)
	seen := testNow.Add(-5 * time.Second)
	child.write(t, line(t, seen, "last"))
	fx.waitRecords(t, 1)

	child.exit()
	fx.clock.nextTimer(t).fire <- testNow

	_, show := startedPair(t, fx)
	assert.Equal(t, startArg(seen.Add(-boundary)), show.args[len(show.args)-1])
}

func TestCursor_IsPersistedAtShutdownAndNeverMovesBack(t *testing.T) {
	fx := newFixture(t, nil)
	fx.start(t)
	newest := testNow.Add(-time.Second)
	fx.log.next(t).write(t, line(t, newest, "new"), line(t, newest.Add(-time.Minute), "older"))
	fx.waitRecords(t, 2)

	fx.stop(t)

	assert.True(t, newest.Equal(fx.store.saved(t)), "saved %v", fx.store.saved(t))
}

func TestCursor_StaysAtTheBackfillWhileItRuns(t *testing.T) {
	fx := newFixture(t, nil)
	since := testNow.Add(-30 * time.Minute)
	fx.persist(since)
	fx.start(t)
	stream, show := startedPair(t, fx)
	reached := since.Add(time.Minute)
	show.write(t, line(t, reached, "backfilled"))
	stream.write(t, line(t, testNow, "live"))
	fx.waitRecords(t, 2)

	fx.stop(t)

	assert.True(t, reached.Equal(fx.store.saved(t)), "saved %v", fx.store.saved(t))
}

func TestShutdown_EndsTheStreamAndTheBackfill(t *testing.T) {
	fx := newFixture(t, nil)
	fx.persist(testNow.Add(-time.Minute))
	fx.start(t)
	stream, show := startedPair(t, fx)

	fx.stop(t)

	for _, child := range []*fakeChild{stream, show} {
		select {
		case <-child.exited:
		default:
			t.Errorf("%s still runs after shutdown", child.args[0])
		}
	}
	fx.log.none(t)
	assert.Empty(t, fx.counter(counterRestarts))
}

func TestShutdown_DuringARestartDelayReturns(t *testing.T) {
	fx := newFixture(t, nil)
	fx.start(t)
	fx.log.next(t).exit()
	fx.clock.nextTimer(t)

	fx.stop(t)

	fx.log.none(t)
}

func TestShutdown_WithoutStartIsQuiet(t *testing.T) {
	fx := newFixture(t, nil)

	fx.stop(t)
}

func TestStart_AMissingStorageExtensionFails(t *testing.T) {
	fx := newFixture(t, nil)

	err := fx.receiver.Start(t.Context(), host{})

	require.ErrorContains(t, err, "file_storage")
}

func TestConsume_ARefusedRecordIsRetriedWithAGrowingDelay(t *testing.T) {
	fx := newFixture(t, nil)
	fx.refuse(2, errors.New("invented refusal"))
	fx.start(t)
	fx.log.next(t).write(t, line(t, testNow, "kept"))

	first := fx.clock.nextTimer(t)
	first.fire <- testNow
	second := fx.clock.nextTimer(t)
	second.fire <- testNow

	fx.waitRecords(t, 1)
	assert.Equal(t, []time.Duration{100 * time.Millisecond, 200 * time.Millisecond}, []time.Duration{first.delay, second.delay})
}

func TestConsume_APermanentErrorDropsTheRecordAndReadsOn(t *testing.T) {
	fx := newFixture(t, nil)
	fx.refuse(1, consumererror.NewPermanent(errors.New("invented rejection")))
	fx.start(t)

	fx.log.next(t).write(t, line(t, testNow, "bad"), line(t, testNow, "good"))

	assert.Contains(t, fx.waitRecords(t, 1)[0].Body().Str(), "good")
	assert.NotZero(t, fx.logged.FilterMessageSnippet("rejected").Len())
	fx.waitCounter(t, counterRejected, map[string]int64{"": 1})
}

func TestConsume_ShutdownEndsARetryAndKeepsTheCursorBeforeTheRecord(t *testing.T) {
	fx := newFixture(t, nil)
	since := testNow.Add(-time.Minute)
	fx.persist(since)
	fx.refuse(1000, errors.New("invented refusal"))
	fx.start(t)
	stream, _ := startedPair(t, fx)
	stream.write(t, line(t, testNow, "refused"))
	fx.clock.nextTimer(t)

	fx.stop(t)

	assert.True(t, since.Equal(fx.store.saved(t)), "saved %v", fx.store.saved(t))
}

func TestStart_AStorageReadErrorFails(t *testing.T) {
	fx := newFixture(t, nil)
	fx.store.getErr = errors.New("invented read error")
	h := host{extensions: map[component.ID]component.Component{storageID: fx.store}}

	require.ErrorContains(t, fx.receiver.Start(t.Context(), h), "invented read error")
}

func TestShutdown_AFailedSaveIsReturned(t *testing.T) {
	fx := newFixture(t, nil)
	h := host{extensions: map[component.ID]component.Component{storageID: fx.store}}
	require.NoError(t, fx.receiver.Start(t.Context(), h))
	fx.store.setErr = errors.New("invented write error")
	fx.log.next(t).write(t, line(t, testNow, "unsaved"))
	fx.waitRecords(t, 1)

	require.ErrorContains(t, fx.receiver.Shutdown(t.Context()), "invented write error")
}

const offset = 40 * time.Millisecond

func TestBackfill_CopiesWithDifferentWallTimesGiveOneRecord(t *testing.T) {
	for name, shift := range map[string]time.Duration{"show later": offset, "show earlier": -offset} {
		t.Run(name, func(t *testing.T) {
			fx := newFixture(t, nil)
			fx.start(t)
			child := fx.log.next(t)
			at := testNow.Add(-time.Second)
			child.write(t, machLine(t, at, 1000, "newest"))
			fx.waitRecords(t, 1)
			child.exit()
			fx.clock.nextTimer(t).fire <- testNow
			stream, show := startedPair(t, fx)

			show.write(t, machLine(t, at.Add(shift), 1000, "newest"), machLine(t, at.Add(-time.Millisecond+shift), 999, "never delivered"), machLine(t, at.Add(time.Millisecond+shift), 1001, "next"))
			fx.waitRecords(t, 3)
			stream.write(t, machLine(t, at.Add(time.Millisecond), 1001, "next"), machLine(t, testNow, 2000, "live"))

			fx.waitRecords(t, 4)
			fx.waitCounter(t, counterLines, map[string]int64{"": 6})
			assert.Equal(t, 4, fx.sink.LogRecordCount())
		})
	}
}

// `log show` prints a boot id that `log stream` leaves empty.
func TestBackfill_ABootIDInOnlyTheLogShowCopyGivesOneRecord(t *testing.T) {
	at := testNow.Add(-time.Second)
	shown := withBootUUID(t, machLine(t, at.Add(offset), 1000, "both"), inventedBootUUID())
	streamed := withBootUUID(t, machLine(t, at, 1000, "both"), "")
	after := machLine(t, testNow, 2000, "after")
	for name, showFirst := range map[string]bool{"log show first": true, "log stream first": false} {
		t.Run(name, func(t *testing.T) {
			fx := newFixture(t, nil)
			fx.persist(testNow.Add(-10 * time.Minute))
			fx.start(t)
			stream, show := startedPair(t, fx)
			first, second, firstLine, secondLine := show, stream, shown, streamed
			if !showFirst {
				first, second, firstLine, secondLine = stream, show, streamed, shown
			}

			first.write(t, firstLine)
			fx.waitRecords(t, 1)
			second.write(t, secondLine, after)

			records := fx.waitRecords(t, 2)
			fx.waitCounter(t, counterLines, map[string]int64{"": 3})
			require.Len(t, fx.records(), 2)
			assert.Equal(t, firstLine, records[0].Body().Str())
			assert.Equal(t, after, records[1].Body().Str())
		})
	}
}

func TestBackfill_RecentEventsSurviveACollectorRestart(t *testing.T) {
	first := newFixture(t, nil)
	first.start(t)
	at := testNow.Add(-time.Second)
	first.log.next(t).write(t, machLine(t, at, 1000, "sent before the restart"))
	first.waitRecords(t, 1)
	first.stop(t)

	second := newFixture(t, nil)
	second.store = first.store
	second.start(t)
	_, show := startedPair(t, second)
	show.write(t, machLine(t, at.Add(offset), 1000, "sent before the restart"), machLine(t, at.Add(2*offset), 1001, "missed"))

	records := second.waitRecords(t, 1)
	assert.Contains(t, records[0].Body().Str(), "missed")
	assert.Equal(t, startArg(at.Add(-boundary)), show.args[len(show.args)-1])
}

func TestKey_FieldsDoNotRunTogether(t *testing.T) {
	a := entry{MachTimestamp: "1", ProcessID: "23", ThreadID: "4", EventMessage: "m"}
	b := entry{MachTimestamp: "12", ProcessID: "3", ThreadID: "4", EventMessage: "m"}
	c := entry{MachTimestamp: "1", ProcessID: "23", ThreadID: "4", EventMessage: "m", Timestamp: "other wall time"}

	assert.NotEqual(t, keyOf(&a), keyOf(&b))
	assert.Equal(t, keyOf(&a), keyOf(&c))
}

func TestKey_WithoutAMachTimestampUsesTheWallTime(t *testing.T) {
	a := entry{Timestamp: "2026-12-02 12:00:00.000001+0000", EventMessage: "m"}
	b := entry{Timestamp: "2026-12-02 12:00:00.000002+0000", EventMessage: "m"}

	assert.NotEqual(t, keyOf(&a), keyOf(&b))
}

func TestBackfill_AFailedLogShowIsRetriedAndHoldsTheSavedTime(t *testing.T) {
	fx := newFixture(t, nil)
	since := testNow.Add(-30 * time.Minute)
	fx.persist(since)
	fx.start(t)
	stream, show := startedPair(t, fx)
	reached := since.Add(time.Minute)
	show.write(t, line(t, reached, "before the failure"))
	stream.write(t, line(t, testNow, "live"))
	fx.waitRecords(t, 2)

	show.fail(errors.New("invented exit status 64"))
	timer := fx.clock.nextTimer(t)
	assert.True(t, reached.Equal(fx.receiver.position.resume()), "resume %v", fx.receiver.position.resume())
	timer.fire <- testNow
	again := fx.log.next(t)

	assert.Equal(t, "show", again.args[0])
	assert.Equal(t, startArg(reached.Add(-boundary)), again.args[len(again.args)-1])
	again.write(t, line(t, reached, "before the failure"), line(t, reached.Add(time.Minute), "rest"))
	again.exit()
	fx.waitRecords(t, 3)
	require.Eventually(t, func() bool { return testNow.Equal(fx.receiver.position.resume()) }, wait, time.Millisecond)
	assert.Equal(t, 3, fx.sink.LogRecordCount())
	assert.NotZero(t, fx.logged.FilterMessageSnippet("backfill").Len())
}

func TestCursor_NeverPassesARecordStillWaitingForThePipeline(t *testing.T) {
	fx := newFixture(t, nil)
	since := testNow.Add(-30 * time.Minute)
	fx.persist(since)
	waiting := since.Add(time.Minute)
	blocked := &blockedSink{LogsSink: fx.sink, word: "waiting", entered: make(chan struct{}, 1)}
	fx.receiver.next = blocked
	fx.start(t)
	stream, show := startedPair(t, fx)
	stream.write(t, line(t, waiting, "waiting"))
	<-blocked.entered
	show.write(t, line(t, testNow.Add(-time.Minute), "newer"))
	show.exit()
	fx.waitRecords(t, 1)

	require.Eventually(t, func() bool { return fx.receiver.position.resume().Before(waiting) }, wait, time.Millisecond)
	fx.stop(t)

	assert.True(t, fx.store.saved(t).Before(waiting), "saved %v", fx.store.saved(t))
}

func TestShutdown_DuringARetryLeavesTheRecordUnmarked(t *testing.T) {
	first := newFixture(t, nil)
	at := testNow.Add(-time.Second)
	first.persist(at.Add(-time.Second))
	first.refuse(1000, errors.New("invented refusal"))
	first.start(t)
	stream, _ := startedPair(t, first)
	stream.write(t, machLine(t, at, 1000, "refused"))
	first.clock.nextTimer(t)
	first.stop(t)

	second := newFixture(t, nil)
	second.store = first.store
	second.start(t)
	_, show := startedPair(t, second)
	show.write(t, machLine(t, at.Add(offset), 1000, "refused"))

	second.waitRecords(t, 1)
}

func TestBackfill_ASavedTimeInTheFutureIsClamped(t *testing.T) {
	fx := newFixture(t, nil)
	fx.persist(testNow.Add(3 * time.Hour))
	fx.start(t)
	stream, show := startedPair(t, fx)

	assert.Equal(t, startArg(testNow), show.args[len(show.args)-1])
	show.exit()
	stream.write(t, line(t, testNow.Add(time.Second), "after the clamp"))
	fx.waitRecords(t, 1)
	require.Eventually(t, func() bool {
		fx.receiver.position.mu.Lock()
		defer fx.receiver.position.mu.Unlock()
		return !fx.receiver.position.backfilling
	}, wait, time.Millisecond, "the backfill ends before the receiver stops")
	fx.stop(t)

	assert.True(t, testNow.Add(time.Second).Equal(fx.store.saved(t)), "saved %v", fx.store.saved(t))
}

func TestNotices_ADropNoticeOnStderrIsCounted(t *testing.T) {
	fx := newFixture(t, nil)
	fx.start(t)
	child := fx.log.next(t)

	assert.True(t, child.notice(dropLine))
	assert.False(t, child.notice("log: invented usage error"))

	fx.waitCounter(t, counterDropped, map[string]int64{"": 1})
}

func TestPosition_AReleasedEventHoldsTheTimeUntilABackfillSucceeds(t *testing.T) {
	p := newPosition()
	require.NoError(t, p.restore(testNow, nil))
	at := testNow.Add(-time.Second)
	require.True(t, p.claim(1, eventKey{1}, at))
	p.release(eventKey{1})

	assert.True(t, p.resume().Before(at), "resume %v", p.resume())
	p.begin(p.resume())
	p.finish()

	assert.True(t, testNow.Equal(p.resume()), "resume %v", p.resume())
}

func TestPosition_WithoutABackfillAReleasedEventHoldsNothing(t *testing.T) {
	p := newPosition()
	require.NoError(t, p.restore(testNow, nil))
	require.True(t, p.claim(1, eventKey{1}, testNow.Add(-time.Second)))
	p.release(eventKey{1})

	p.forget()

	assert.True(t, testNow.Equal(p.resume()))
}

func TestPosition_UnusableSavedKeysAreReported(t *testing.T) {
	assert.Error(t, newPosition().restore(testNow, []byte("short")))
}

func TestPosition_TheSavedKeysAreBounded(t *testing.T) {
	p := newPosition()
	for i := range defaultMaxSaved + 10 {
		key := eventKey{byte(i), byte(i >> 8)}
		at := testNow.Add(time.Duration(i) * time.Millisecond)
		p.claim(1, key, at)
		p.done(key, at, false)
	}

	restored := newPosition()
	require.NoError(t, restored.restore(p.resume(), p.snapshot(defaultMaxSaved)))

	assert.Len(t, restored.seen, defaultMaxSaved)
	assert.Equal(t, testNow.Add(9*time.Millisecond+truncationSlack), restored.edge(p.resume()), "the edge rises past the newest key left out")
}

func deliverMany(p *position, n int, from time.Time) {
	for i := range n {
		key := eventKey{byte(i), byte(i >> 8), 1}
		at := from.Add(time.Duration(i) * time.Millisecond)
		p.claim(1, key, at)
		p.done(key, at, false)
	}
}

func TestPosition_TheSavedFloorStaysBelowAHeldEvent(t *testing.T) {
	p := newPosition()
	require.True(t, p.claim(2, eventKey{9}, testNow))
	deliverMany(p, defaultMaxSaved+100, testNow.Add(time.Millisecond))

	restored := newPosition()
	require.NoError(t, restored.restore(p.resume(), p.snapshot(defaultMaxSaved)))

	assert.True(t, restored.edge(p.resume()).Before(testNow), "edge %v skips the held event", restored.edge(p.resume()))
}

func TestPosition_AReleaseDuringABackfillOutlivesItsFinish(t *testing.T) {
	p := newPosition()
	require.NoError(t, p.restore(testNow, nil))
	p.begin(testNow)
	require.True(t, p.claim(1, eventKey{1}, testNow.Add(-time.Second)))
	p.release(eventKey{1})

	p.finish()

	assert.True(t, p.resume().Before(testNow.Add(-time.Second)), "resume %v", p.resume())
}

func TestPosition_AFirstEventThatWasNotTakenGivesATimeToResumeFrom(t *testing.T) {
	p := newPosition()
	require.True(t, p.claim(1, eventKey{1}, testNow))
	p.release(eventKey{1})

	assert.Equal(t, testNow.Add(-time.Nanosecond), p.resume())
}

func TestPosition_ATruncatedSaveKeepsTheKeysNextToABackfillsProgress(t *testing.T) {
	p := newPosition()
	require.NoError(t, p.restore(testNow, nil))
	p.begin(testNow)
	n := 3 * defaultMaxSaved
	for i := range n {
		key := eventKey{byte(i), byte(i >> 8), 2}
		at := testNow.Add(time.Duration(i+1) * time.Millisecond)
		p.claim(1, key, at)
		p.done(key, at, true)
	}

	restored := newPosition()
	require.NoError(t, restored.restore(p.resume(), p.snapshot(defaultMaxSaved)))

	last := eventKey{byte(n - 1), byte((n - 1) >> 8), 2}
	assert.Contains(t, restored.seen, last)
	assert.Equal(t, testNow.Add(time.Duration(n-defaultMaxSaved)*time.Millisecond+truncationSlack), restored.edge(p.resume()))
}

func TestCursor_KeysAreSavedWhileTheTimeIsHeld(t *testing.T) {
	fx := newFixture(t, nil)
	fx.persist(testNow.Add(-time.Minute))
	blocked := &blockedSink{LogsSink: fx.sink, word: "waiting", entered: make(chan struct{}, 1)}
	fx.receiver.next = blocked
	fx.start(t)
	stream, show := startedPair(t, fx)
	stream.write(t, line(t, testNow.Add(-50*time.Second), "waiting"))
	<-blocked.entered
	show.write(t, line(t, testNow.Add(-40*time.Second), "first"))
	fx.waitRecords(t, 1)
	fx.clock.advance(fx.receiver.cfg.SaveInterval)
	show.write(t, line(t, testNow.Add(-39*time.Second), "second"))

	require.Eventually(t, func() bool {
		raw, err := fx.store.Get(context.Background(), recentKey)
		return err == nil && len(raw) == 8+2*savedSize
	}, wait, time.Millisecond)
}

func TestBackfill_AnEventJustBelowTheSavedFloorIsNotRepeatedByItsLaterShowTime(t *testing.T) {
	first := newFixture(t, nil)
	first.start(t)
	newest := testNow.Add(-time.Second)
	below := newest.Add(-boundary - 20*time.Millisecond)
	first.log.next(t).write(t, machLine(t, below, 1000, "below the floor"), machLine(t, newest, 2000, "newest"))
	first.waitRecords(t, 2)
	first.stop(t)

	second := newFixture(t, nil)
	second.store = first.store
	second.start(t)
	_, show := startedPair(t, second)
	show.write(t, machLine(t, below.Add(offset), 1000, "below the floor"), machLine(t, newest.Add(offset), 2000, "newest"), machLine(t, newest.Add(2*offset), 2001, "missed"))

	assert.Contains(t, second.waitRecords(t, 1)[0].Body().Str(), "missed")
	assert.Equal(t, 1, second.sink.LogRecordCount())
}

func TestBackfill_WaitsUntilTheStreamHasAttached(t *testing.T) {
	fx := newFixture(t, nil)
	fx.log.silent = true
	fx.persist(testNow.Add(-time.Minute))
	fx.start(t)
	stream := fx.log.next(t)
	fx.log.none(t)

	stream.write(t, headerLine)

	assert.Equal(t, "show", fx.log.next(t).args[0])
}

func TestBackfill_RunsAgainWhenTheStreamAttachedAfterIt(t *testing.T) {
	fx := newFixture(t, nil)
	fx.log.silent = true
	fx.receiver.attachWait = 10 * time.Millisecond
	since := testNow.Add(-time.Minute)
	fx.persist(since)
	fx.start(t)
	stream, early := startedPair(t, fx)
	early.write(t, line(t, since.Add(time.Second), "before the stream attached"))
	early.exit()
	fx.waitRecords(t, 1)
	fx.log.none(t)
	assert.True(t, since.Add(time.Second).Equal(fx.receiver.position.resume()), "resume %v", fx.receiver.position.resume())

	stream.write(t, line(t, testNow, "live"))
	again := fx.log.next(t)
	assert.Equal(t, startArg(since), again.args[len(again.args)-1], "a repeat reads no further back than the first run")
	again.write(t, line(t, since.Add(-time.Second), "sent before the restart"), line(t, since.Add(time.Second), "before the stream attached"), line(t, testNow.Add(-time.Second), "in the gap"))
	again.exit()

	fx.waitRecords(t, 3)
	require.Eventually(t, func() bool { return testNow.Equal(fx.receiver.position.resume()) }, wait, time.Millisecond)
	assert.Equal(t, 3, fx.sink.LogRecordCount())
	assert.NotZero(t, fx.logged.FilterMessageSnippet("not attached").Len())
}

func TestShutdown_WhileTheBackfillWaitsForTheStreamReturns(t *testing.T) {
	fx := newFixture(t, nil)
	fx.log.silent = true
	since := testNow.Add(-time.Minute)
	fx.persist(since)
	fx.start(t)
	fx.log.next(t)

	fx.stop(t)

	fx.log.none(t)
	assert.True(t, since.Equal(fx.store.saved(t)))
}

// The record logged in the gap is one that neither fake child ever writes.
func TestBackfill_ARecordLogShowDoesNotReturnIsPassedOverWithoutAWarning(t *testing.T) {
	fx := newFixture(t, nil)
	since := testNow.Add(-10 * time.Minute)
	fx.persist(since)
	fx.start(t)
	_, show := startedPair(t, fx)
	before := line(t, since.Add(time.Minute), "before the missing record")
	after := line(t, since.Add(3*time.Minute), "after the missing record")

	show.write(t, before, after, finishLine)
	show.exit()
	fx.waitRecords(t, 2)
	require.Eventually(t, func() bool { return since.Add(3 * time.Minute).Equal(fx.receiver.position.resume()) }, wait, time.Millisecond)
	fx.log.none(t)
	fx.stop(t)

	records := fx.records()
	require.Len(t, records, 2)
	assert.Equal(t, before, records[0].Body().Str())
	assert.Equal(t, after, records[1].Body().Str())
	assert.Empty(t, fx.logged.All(), "the observer holds warnings and errors")
	assert.True(t, since.Add(3*time.Minute).Equal(fx.store.saved(t)), "saved %v", fx.store.saved(t))
}

func TestPosition_AtMost200000EventKeysAreHeld(t *testing.T) {
	p := newPosition()
	for i := range 199_999 {
		p.seen[eventKey{byte(i), byte(i >> 8), byte(i >> 16)}] = seenEvent{child: 1}
	}
	last, above := eventKey{3: 1}, eventKey{3: 2}

	require.True(t, p.claim(1, last, testNow))
	require.True(t, p.claim(1, above, testNow))

	assert.Len(t, p.seen, 200_000)
	assert.False(t, p.claim(2, last, testNow), "an event with a key is taken once")
	assert.True(t, p.claim(2, above, testNow), "an event above the cap has no key")
}

func TestCursor_IsSavedAtMostEveryFiveSeconds(t *testing.T) {
	fx := newFixture(t, nil)
	r := fx.receiver
	r.client = fx.store
	saveEvent := func(key byte, at time.Time) {
		require.True(t, r.position.claim(1, eventKey{key}, at))
		r.position.done(eventKey{key}, at, false)
		require.NoError(t, r.save(t.Context(), false))
	}
	first := testNow.Add(-3 * time.Second)

	saveEvent(1, first)
	fx.clock.advance(5*time.Second - time.Nanosecond)
	saveEvent(2, first.Add(time.Second))
	assert.True(t, first.Equal(fx.store.saved(t)), "saved %v", fx.store.saved(t))

	fx.clock.advance(time.Nanosecond)
	saveEvent(3, first.Add(2*time.Second))
	assert.True(t, first.Add(2*time.Second).Equal(fx.store.saved(t)), "saved %v", fx.store.saved(t))
}

// savedByAFirstRun delivers one event at the given time and stops, which saves the time and the key.
func savedByAFirstRun(t *testing.T, at time.Time) *fakeStorage {
	t.Helper()
	first := newFixture(t, nil)
	first.start(t)
	first.log.next(t).write(t, line(t, at, "sent before the restart"))
	first.waitRecords(t, 1)
	first.stop(t)
	return first.store
}

// showStart is the `--start` value of a `log show` run for t.
func showStart(t time.Time) string { return t.Local().Format("2006-01-02 15:04:05-0700") }

func assertReadsFromTenSecondsBefore(t *testing.T, fx *fixture, show *fakeChild, at time.Time) {
	t.Helper()
	assert.Equal(t, showStart(at.Add(-10*time.Second)), show.args[len(show.args)-1])
	edge := at.Add(-10 * time.Second)
	sent := fx.sink.LogRecordCount()

	show.write(t, line(t, edge.Add(-time.Microsecond), "below"), line(t, edge, "at the edge"), line(t, edge.Add(time.Microsecond), "above"))

	records := waitLast(t, fx, "above")
	require.Len(t, records, sent+1)
}

// waitLast waits until the newest record holds message, the last line a child wrote.
func waitLast(t *testing.T, fx *fixture, message string) []plog.LogRecord {
	t.Helper()
	require.Eventually(t, func() bool {
		records := fx.records()
		return len(records) > 0 && strings.Contains(records[len(records)-1].Body().Str(), message)
	}, wait, time.Millisecond, "no record %q", message)
	return fx.records()
}

func TestBackfill_WithSavedKeysReadsFromTenSecondsBeforeTheSavedTime(t *testing.T) {
	at := testNow.Add(-time.Minute)
	fx := newFixture(t, nil)
	fx.store = savedByAFirstRun(t, at)
	fx.start(t)
	_, show := startedPair(t, fx)

	assertReadsFromTenSecondsBefore(t, fx, show, at)
}

func TestRestart_BackfillReadsFromTenSecondsBeforeTheLastEvent(t *testing.T) {
	at := testNow.Add(-time.Minute)
	fx := newFixture(t, nil)
	fx.start(t)
	child := fx.log.next(t)
	child.write(t, line(t, at, "last"))
	fx.waitRecords(t, 1)
	child.exit()
	fx.clock.nextTimer(t).fire <- testNow
	_, show := startedPair(t, fx)

	assertReadsFromTenSecondsBefore(t, fx, show, at)
}

func TestBackfill_ASaveKeepsAtMost2048Keys(t *testing.T) {
	first := testNow.Add(-5 * time.Second)
	at := func(i int) time.Time { return first.Add(time.Duration(i) * time.Millisecond) }
	for name, test := range map[string]struct {
		delivered int
		// repeated lists what the backfill after a restart delivers.
		repeated []string
	}{
		"2048 events keep every key and the edge":       {2048, []string{"never delivered", "missed"}},
		"the 2049th event drops the oldest of the keys": {2049, []string{"missed"}},
	} {
		t.Run(name, func(t *testing.T) {
			before := newFixture(t, nil)
			before.start(t)
			child := before.log.next(t)
			for i := range test.delivered {
				child.write(t, line(t, at(i), "sent"))
			}
			before.waitRecords(t, test.delivered)
			before.stop(t)

			saved := newPosition()
			keys, err := before.store.Get(t.Context(), "recent_events")
			require.NoError(t, err)
			require.NoError(t, saved.restore(before.store.saved(t), keys))
			assert.Len(t, saved.seen, 2048)

			after := newFixture(t, nil)
			after.store = before.store
			after.start(t)
			_, show := startedPair(t, after)
			newest := at(test.delivered - 1)
			// The oldest event is the one a full save leaves out; the edge must cover it.
			show.write(t, line(t, first.Add(-time.Millisecond), "never delivered"), line(t, at(0), "sent"),
				line(t, at(1), "sent"), line(t, newest, "sent"), line(t, newest.Add(time.Millisecond), "missed"))

			records := waitLast(t, after, "missed")
			require.Len(t, records, len(test.repeated))
			for i, message := range test.repeated {
				assert.Contains(t, records[i].Body().Str(), message)
			}
		})
	}
}

func TestTelemetry_CreatesExactlyTheseCounters(t *testing.T) {
	var names []string
	settings := receivertest.NewNopSettings(NewFactory().Type())
	settings.MeterProvider = namingProvider{names: &names}

	_, err := newReceiver(settings, NewFactory().CreateDefaultConfig().(*Config), nil, nil, systemClock{})

	require.NoError(t, err)
	assert.ElementsMatch(t, []string{
		"otelcol_macos_log_stream_restarts",
		"otelcol_macos_log_stream_lines",
		"otelcol_macos_log_stream_parse_failures",
		"otelcol_macos_log_stream_dropped_notices",
		"otelcol_macos_log_stream_rejected_records",
	}, names)
	assert.Equal(t, 5, reflect.TypeFor[counters]().NumField())
}

func TestTelemetry_RecordsTheseNamesAndReasons(t *testing.T) {
	fx := newFixture(t, func(c *Config) { c.MaxLineBytes = 1024 })
	fx.refuse(1, consumererror.NewPermanent(errors.New("invented rejection")))
	fx.start(t)
	child := fx.log.next(t)
	child.write(t, headerLine, `{"timestamp": "2026-12-02`, line(t, testNow, strings.Repeat("x", 9000)), dropLine,
		line(t, testNow, "rejected"), line(t, testNow.Add(time.Millisecond), "taken"))
	fx.waitRecords(t, 1)
	child.exit()
	fx.clock.nextTimer(t).fire <- testNow
	startedPair(t, fx)

	want := map[string]map[string]int64{
		"otelcol_macos_log_stream_restarts":         {"": 1},
		"otelcol_macos_log_stream_lines":            {"": 6},
		"otelcol_macos_log_stream_parse_failures":   {"reason=header": 1, "reason=malformed": 1, "reason=oversize": 1},
		"otelcol_macos_log_stream_dropped_notices":  {"": 1},
		"otelcol_macos_log_stream_rejected_records": {"": 1},
	}
	assert.EventuallyWithT(t, func(c *assert.CollectT) { assert.Equal(c, want, recorded(c, fx)) }, wait, time.Millisecond)
}

// recorded is every metric the telemetry holds, by name and then by encoded attributes.
func recorded(t require.TestingT, fx *fixture) map[string]map[string]int64 {
	var data metricdata.ResourceMetrics
	require.NoError(t, fx.tel.Reader.Collect(context.Background(), &data))
	out := map[string]map[string]int64{}
	for _, scope := range data.ScopeMetrics {
		for _, m := range scope.Metrics {
			sum, ok := m.Data.(metricdata.Sum[int64])
			require.True(t, ok, "%s is not an int64 sum", m.Name)
			out[m.Name] = map[string]int64{}
			for _, point := range sum.DataPoints {
				out[m.Name][point.Attributes.Encoded(attribute.DefaultEncoder())] = point.Value
			}
		}
	}
	return out
}

func startedPair(t *testing.T, fx *fixture) (stream, show *fakeChild) {
	t.Helper()
	for range 2 {
		child := fx.log.next(t)
		if child.args[0] == "show" {
			show = child
		} else {
			stream = child
		}
	}
	require.NotNil(t, stream)
	require.NotNil(t, show)
	return stream, show
}

func TestPosition_ASmallerKeyLimitKeepsOnlyThatManyKeys(t *testing.T) {
	p := newPosition()
	for i := range 40 {
		key := eventKey{byte(i)}
		at := testNow.Add(time.Duration(i) * time.Millisecond)
		p.claim(1, key, at)
		p.done(key, at, false)
	}

	restored := newPosition()
	require.NoError(t, restored.restore(p.resume(), p.snapshot(10)))

	assert.Len(t, restored.seen, 10)
}

func TestSave_NoMoreOftenThanTheConfiguredInterval(t *testing.T) {
	fx := newFixture(t, func(c *Config) { c.SaveInterval = 10 * time.Second })
	fx.receiver.client = fx.store
	first := eventKey{1}
	fx.receiver.position.claim(1, first, testNow)
	fx.receiver.position.done(first, testNow, false)
	require.NoError(t, fx.receiver.save(context.Background(), false))
	savedAt := fx.receiver.savedAt
	second := eventKey{2}
	fx.receiver.position.claim(1, second, testNow.Add(time.Second))
	fx.receiver.position.done(second, testNow.Add(time.Second), false)

	fx.clock.advance(9 * time.Second)
	require.NoError(t, fx.receiver.save(context.Background(), false))
	assert.Equal(t, savedAt, fx.receiver.savedAt, "inside the interval")

	fx.clock.advance(time.Second)
	require.NoError(t, fx.receiver.save(context.Background(), false))
	assert.True(t, fx.receiver.savedAt.After(savedAt), "at the interval")
}

func TestSave_TheSavedKeysFollowMaxSavedKeys(t *testing.T) {
	fx := newFixture(t, func(c *Config) { c.MaxSavedKeys = 5 })
	fx.receiver.client = fx.store
	for i := range 20 {
		key := eventKey{byte(i)}
		at := testNow.Add(time.Duration(i) * time.Millisecond)
		fx.receiver.position.claim(1, key, at)
		fx.receiver.position.done(key, at, false)
	}

	require.NoError(t, fx.receiver.save(context.Background(), true))

	raw, err := fx.store.Get(context.Background(), recentKey)
	require.NoError(t, err)
	assert.Len(t, raw, 8+5*savedSize)
}
