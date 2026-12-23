// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package logcap

import (
	"errors"
	"strconv"
	"testing"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func newLogger(c *clock) (*zap.Logger, *observer.ObservedLogs) {
	core, logs := observer.New(zapcore.DebugLevel)
	return zap.New(Wrap(core, Options{Now: c.now})), logs
}

func suppressed(e observer.LoggedEntry) (int64, bool) {
	v, ok := e.ContextMap()[SuppressedKey]
	if !ok {
		return 0, false
	}
	return v.(int64), true
}

func TestHourOfIdenticalErrors(t *testing.T) {
	c := &clock{t: time.Unix(0, 0)}
	l, logs := newLogger(c)
	for range 3600 {
		l.Error("Failed to read events from subscription", zap.Error(errors.New("channel not found")))
		c.t = c.t.Add(time.Second)
	}
	got := logs.All()
	if len(got) > 13 || len(got) < 12 {
		t.Fatalf("emitted %d records, want 12 or 13", len(got))
	}
	if _, ok := suppressed(got[0]); ok {
		t.Error("first record carries suppressed")
	}
	for i, e := range got[1:] {
		n, ok := suppressed(e)
		if !ok || n != 299 {
			t.Errorf("record %d: suppressed=%d ok=%v, want 299", i+1, n, ok)
		}
	}
}

func TestChannelCountedSeparately(t *testing.T) {
	c := &clock{t: time.Unix(0, 0)}
	l, logs := newLogger(c)
	for range 3 {
		l.Error("read failed", zap.String("channel", "A"))
		l.Error("read failed", zap.String("channel", "B"))
		l.Error("read failed", zap.String("channel", "B"))
	}
	if logs.Len() != 2 {
		t.Fatalf("emitted %d, want 2", logs.Len())
	}
	c.t = c.t.Add(5 * time.Minute)
	l.Error("read failed", zap.String("channel", "B"))
	e := logs.All()[2]
	if n, ok := suppressed(e); !ok || n != 5 {
		t.Errorf("suppressed=%d ok=%v, want 5", n, ok)
	}
}

func TestChannelFromWith(t *testing.T) {
	c := &clock{t: time.Unix(0, 0)}
	l, logs := newLogger(c)
	a, b := l.With(zap.String("channel", "A")), l.With(zap.String("channel", "B"))
	a.Error("x")
	b.Error("x")
	a.Error("x")
	if logs.Len() != 2 {
		t.Fatalf("emitted %d, want 2", logs.Len())
	}
}

func TestDifferentErrorText(t *testing.T) {
	c := &clock{t: time.Unix(0, 0)}
	l, logs := newLogger(c)
	l.Error("m", zap.Error(errors.New("one")))
	l.Error("m", zap.Error(errors.New("two")))
	if logs.Len() != 2 {
		t.Fatalf("emitted %d, want 2", logs.Len())
	}
}

func TestNonMatchingPass(t *testing.T) {
	c := &clock{t: time.Unix(0, 0)}
	l, logs := newLogger(c)
	for range 50 {
		l.Info("tick")
		l.Warn("warned", zap.Error(errors.New("same")))
	}
	if logs.Len() != 100 {
		t.Fatalf("emitted %d, want 100", logs.Len())
	}
	for _, e := range logs.All() {
		if _, ok := suppressed(e); ok {
			t.Fatal("non-Error record carries suppressed")
		}
	}
}

func TestPruneKeepsPendingCounts(t *testing.T) {
	c := &clock{t: time.Unix(0, 0)}
	l, logs := newLogger(c)
	l.Error("keep")
	l.Error("keep")
	for i := range pruneAbove + 10 {
		l.Error("other", zap.Error(errors.New(strconv.Itoa(i))))
	}
	c.t = c.t.Add(6 * time.Minute)
	l.Error("trigger")
	before := logs.Len()
	l.Error("keep")
	e := logs.All()[before]
	if n, ok := suppressed(e); !ok || n != 1 {
		t.Errorf("suppressed=%d ok=%v, want 1", n, ok)
	}
}
