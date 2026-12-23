// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package windows

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

var errChannelGone = errors.New("channel not found")

type fakeSubscription struct {
	now        *time.Time
	start      time.Time
	failReads  int
	failOpens  int
	opens      []time.Duration
	closeCount int
}

func (s *fakeSubscription) open() error {
	if s.failOpens > 0 {
		s.failOpens--
		return errChannelGone
	}
	s.opens = append(s.opens, s.now.Sub(s.start))
	return nil
}

func (s *fakeSubscription) close() error {
	s.closeCount++
	return nil
}

func (s *fakeSubscription) read() error {
	if s.failReads > 0 {
		s.failReads--
		return errChannelGone
	}
	return nil
}

type reopenRig struct {
	now          time.Time
	subscription *fakeSubscription
	reopener     *reopener
	logs         *observer.ObservedLogs
}

func newReopenRig() *reopenRig {
	rig := &reopenRig{now: time.Unix(1_000_000, 0)}
	rig.subscription = &fakeSubscription{now: &rig.now, start: rig.now}
	core, logs := observer.New(zap.WarnLevel)
	rig.logs = logs
	query := "<QueryList/>"
	rig.reopener = newReopener(zap.New(core), "Application", &query, rig.subscription.close, rig.subscription.open)
	rig.reopener.now = func() time.Time { return rig.now }
	return rig
}

// poll mirrors one readBatch call and reports whether the read succeeded.
func (rig *reopenRig) poll() bool {
	if !rig.reopener.tryReopenIfDue() {
		return false
	}
	if err := rig.subscription.read(); err != nil {
		rig.reopener.handleReadFailure(err)
		return false
	}
	rig.reopener.resetWait()
	return true
}

func (rig *reopenRig) runUntilRead() {
	for range 100_000 {
		if rig.poll() {
			return
		}
		rig.now = rig.now.Add(500 * time.Millisecond)
	}
}

func TestReopenBacksOff(t *testing.T) {
	rig := newReopenRig()
	rig.subscription.failReads = 3

	rig.runUntilRead()

	assert.Equal(t, []time.Duration{time.Second, 3 * time.Second, 7 * time.Second}, rig.subscription.opens)
	assert.Equal(t, 3, rig.subscription.closeCount)
}

func TestReopenBackoffResetsAfterRead(t *testing.T) {
	rig := newReopenRig()
	rig.subscription.failReads = 3
	rig.runUntilRead()

	rig.subscription.failReads = 1
	failedAt := rig.now.Sub(rig.subscription.start)
	rig.runUntilRead()

	require.Len(t, rig.subscription.opens, 4)
	assert.Equal(t, failedAt+time.Second, rig.subscription.opens[3])
}

func TestReopenLogNamesChannelAndQuery(t *testing.T) {
	rig := newReopenRig()
	rig.subscription.failReads = 1

	rig.runUntilRead()

	entries := rig.logs.All()
	require.Len(t, entries, 1)
	fields := entries[0].ContextMap()
	assert.Equal(t, "Application", fields["channel"])
	assert.Equal(t, "<QueryList/>", fields["query"])
	assert.Contains(t, fields["error"], errChannelGone.Error())
}

func TestReopenWaitStopsAtFiveMinutes(t *testing.T) {
	rig := newReopenRig()
	rig.subscription.failReads = 20

	rig.runUntilRead()

	require.Len(t, rig.subscription.opens, 20)
	finalWait := rig.subscription.opens[19] - rig.subscription.opens[18]
	assert.Equal(t, 5*time.Minute, finalWait)
}

func TestReopenFailedOpenKeepsBackingOff(t *testing.T) {
	rig := newReopenRig()
	rig.subscription.failReads = 1
	rig.subscription.failOpens = 2

	rig.runUntilRead()

	assert.Equal(t, []time.Duration{7 * time.Second}, rig.subscription.opens)
}

func TestReopenReadyWhileOpen(t *testing.T) {
	rig := newReopenRig()

	assert.True(t, rig.reopener.tryReopenIfDue())
	assert.Empty(t, rig.subscription.opens)
}
