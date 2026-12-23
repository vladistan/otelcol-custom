// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// Package logcap wraps a zapcore.Core and limits repeated Error records.
package logcap

import (
	"sync"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

// SuppressedKey is the field that carries the count of dropped repeats.
const SuppressedKey = "suppressed"

const pruneAbove = 256

// Options sets the repeat window and the clock; zero values mean 5 minutes and time.Now.
type Options struct {
	Window time.Duration
	Now    func() time.Time
}

type slot struct {
	start   time.Time
	dropped int
}

type state struct {
	mu     sync.Mutex
	window time.Duration
	now    func() time.Time
	slots  map[string]*slot
}

// Core limits Error records by message, error text and channel.
type Core struct {
	zapcore.Core
	st     *state
	fields []zapcore.Field
}

// Wrap returns inner behind a limiter; every Core derived with With shares its state.
func Wrap(inner zapcore.Core, opts Options) *Core {
	if opts.Window <= 0 {
		opts.Window = 5 * time.Minute
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &Core{Core: inner, st: &state{window: opts.Window, now: opts.Now, slots: map[string]*slot{}}}
}

// With adds fields to the inner core and to the key.
func (c *Core) With(fields []zapcore.Field) zapcore.Core {
	kept := make([]zapcore.Field, 0, len(c.fields)+len(fields))
	kept = append(append(kept, c.fields...), fields...)
	return &Core{Core: c.Core.With(fields), st: c.st, fields: kept}
}

// Check registers this core, not the inner one, so Write sees the record.
func (c *Core) Check(ent zapcore.Entry, ce *zapcore.CheckedEntry) *zapcore.CheckedEntry {
	if c.Enabled(ent.Level) {
		return ce.AddCore(ent, c)
	}
	return ce
}

// Write passes a record unless it is an Error repeated inside the window.
func (c *Core) Write(ent zapcore.Entry, fields []zapcore.Field) error {
	if ent.Level != zapcore.ErrorLevel {
		return c.Core.Write(ent, fields)
	}
	n, pass := c.st.admit(c.key(ent, fields))
	if !pass {
		return nil
	}
	if n > 0 {
		fields = append(fields[:len(fields):len(fields)], zap.Int(SuppressedKey, n))
	}
	return c.Core.Write(ent, fields)
}

func (c *Core) key(ent zapcore.Entry, fields []zapcore.Field) string {
	enc := zapcore.NewMapObjectEncoder()
	for _, f := range c.fields {
		f.AddTo(enc)
	}
	for _, f := range fields {
		f.AddTo(enc)
	}
	text, _ := enc.Fields["error"].(string)
	channel, _ := enc.Fields["channel"].(string)
	return ent.Message + "\x00" + text + "\x00" + channel
}

// admit reports whether to emit the record and how many repeats it replaces.
func (s *state) admit(key string) (int, bool) {
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	sl, ok := s.slots[key]
	if !ok {
		if len(s.slots) >= pruneAbove {
			s.prune(now)
		}
		s.slots[key] = &slot{start: now}
		return 0, true
	}
	if now.Sub(sl.start) < s.window {
		sl.dropped++
		return 0, false
	}
	n := sl.dropped
	sl.start, sl.dropped = now, 0
	return n, true
}

func (s *state) prune(now time.Time) {
	for k, sl := range s.slots {
		if sl.dropped == 0 && now.Sub(sl.start) >= s.window {
			delete(s.slots, k)
		}
	}
}
