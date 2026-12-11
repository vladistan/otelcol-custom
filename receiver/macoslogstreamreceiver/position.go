// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// cspell:ignore macos nosec

package macoslogstreamreceiver

import (
	"cmp"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	// boundary is how far before the saved time a backfill reads again: the two
	// commands print wall times for one event that differ.
	boundary = 10 * time.Second
	// truncationSlack lifts the floor past the keys a full save leaves out,
	// whose events `log show` times a little later than `log stream` did.
	truncationSlack = 250 * time.Millisecond
	// keyWindow keeps the keys of delivered events for stream lines that arrive late.
	keyWindow       = 30 * time.Second
	pruneEvery      = 1024
	maxKeys         = 200_000
	defaultMaxSaved = 2048
)

type eventKey [sha256.Size / 2]byte

// keyOf identifies an event by its Mach time, which `log stream` and `log show`
// agree on; the wall time stands in only when a line has none.
func keyOf(e *entry) eventKey {
	clockValue := e.MachTimestamp.String()
	if clockValue == "" {
		clockValue = e.Timestamp
	}
	sum := sha256.Sum256([]byte(strings.Join([]string{clockValue, e.ProcessID.String(), e.ThreadID.String(), e.EventMessage}, "\x00")))
	return eventKey(sum[:])
}

type seenEvent struct {
	child     int
	at        time.Time
	delivered bool
}

// position tracks the time to resume from and the events already taken, so that
// a backfill and a stream give one record for an event.
type position struct {
	mu          sync.Mutex
	newest      time.Time
	backfilled  time.Time
	backfilling bool
	// floor is the time up to which a saved state has no complete list of keys.
	floor   time.Time
	seen    map[eventKey]seenEvent
	pending map[eventKey]time.Time
	// released holds the events given up undelivered, until a backfill has read past them.
	released map[eventKey]time.Time
	// covered lists the events released before the running backfill began.
	covered  []eventKey
	children int
	claims   int
}

func newPosition() *position {
	return &position{seen: map[eventKey]seenEvent{}, pending: map[eventKey]time.Time{}, released: map[eventKey]time.Time{}}
}

// nextChild numbers a log child; only an event taken by another child is a duplicate.
func (p *position) nextChild() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.children++
	return p.children
}

// resume is the time a next backfill starts from. It stays at the progress of an
// unfinished backfill and never passes an event that the pipeline has not taken.
func (p *position) resume() time.Time {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.resumeLocked()
}

func (p *position) resumeLocked() time.Time {
	at := p.newest
	if p.backfilling {
		at = p.backfilled
	}
	for _, held := range []map[eventKey]time.Time{p.pending, p.released} {
		for _, waiting := range held {
			if !waiting.IsZero() && (at.IsZero() || !at.Before(waiting)) {
				at = waiting.Add(-time.Nanosecond)
			}
		}
	}
	return at
}

// clamp pulls back a time that lies after now, as left by a clock that was set back.
func (p *position) clamp(now time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.newest.After(now) {
		p.newest = now
	}
	if p.backfilled.After(now) {
		p.backfilled = now
	}
	if p.floor.After(now) {
		p.floor = time.Time{}
	}
}

// begin marks a backfill from since as running.
func (p *position) begin(since time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.backfilling, p.backfilled = true, since
	p.covered = slices.AppendSeq(p.covered[:0], maps.Keys(p.released))
}

func (p *position) finish() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.backfilling = false
	for _, key := range p.covered {
		delete(p.released, key)
	}
}

// forget drops the hold of released events, for a receiver that runs no backfill.
func (p *position) forget() {
	p.mu.Lock()
	defer p.mu.Unlock()
	clear(p.released)
}

// edge is the time up to which a backfill from since skips every event. After it,
// the keys decide; with no keys at all, nothing up to since is read again.
func (p *position) edge(since time.Time) time.Time {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.seen) == 0 {
		return since
	}
	if edge := since.Add(-boundary); edge.After(p.floor) {
		return edge
	}
	return p.floor
}

// claim takes an event for child. It is false when another child holds it.
func (p *position) claim(child int, key eventKey, at time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if first, ok := p.seen[key]; ok {
		return first.child == child
	}
	if p.claims++; p.claims%pruneEvery == 0 {
		p.pruneLocked()
	}
	if len(p.seen) < maxKeys {
		p.seen[key] = seenEvent{child: child, at: at}
	}
	p.pending[key] = at
	return true
}

func (p *position) pruneLocked() {
	oldest := p.resumeLocked().Add(-keyWindow)
	for key, event := range p.seen {
		if event.delivered && event.at.Before(oldest) {
			delete(p.seen, key)
		}
	}
}

// done ends a claim of an event that needs no other delivery.
func (p *position) done(key eventKey, at time.Time, fromBackfill bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.pending, key)
	delete(p.released, key)
	if event, ok := p.seen[key]; ok {
		event.delivered = true
		p.seen[key] = event
	}
	if at.After(p.newest) {
		p.newest = at
	}
	if fromBackfill && at.After(p.backfilled) {
		p.backfilled = at
	}
}

// release gives up a claim of an event that was not delivered, so that a later
// child reads it again. The time stays held until then.
func (p *position) release(key eventKey) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.seen, key)
	if at, ok := p.pending[key]; ok {
		p.released[key] = at
		delete(p.pending, key)
	}
}

const savedSize = 8 + sha256.Size/2

// snapshot encodes the floor, then time and key of each event delivered after
// the floor less boundary: an event below the floor in stream time can be above
// it in the later time of `log show`.
func (p *position) snapshot(limit int) []byte {
	p.mu.Lock()
	defer p.mu.Unlock()
	floor := p.resumeLocked().Add(-boundary)
	type saved struct {
		key eventKey
		at  time.Time
	}
	var events []saved
	for key, event := range p.seen {
		if event.delivered && event.at.After(floor.Add(-boundary)) {
			events = append(events, saved{key, event.at})
		}
	}
	slices.SortFunc(events, func(a, b saved) int { return cmp.Compare(a.at.UnixNano(), b.at.UnixNano()) })
	if len(events) > limit {
		// Keep the keys next to the resume time, with room for a stream that is ahead of a backfill.
		resume := p.resumeLocked()
		ahead, _ := slices.BinarySearchFunc(events, resume.UnixNano()+1, func(e saved, t int64) int { return cmp.Compare(e.at.UnixNano(), t) })
		end := max(limit, min(len(events), ahead+limit/4))
		if !p.backfilling {
			end = len(events)
		}
		if start := end - limit; start > 0 {
			if lifted := events[start-1].at.Add(truncationSlack); lifted.After(floor) {
				floor = lifted
			}
			if floor.After(resume) {
				floor = resume
			}
		}
		events = events[end-limit : end]
	}
	if p.floor.After(floor) {
		floor = p.floor
	}
	// The floor never skips an event that was not delivered.
	for _, held := range []map[eventKey]time.Time{p.pending, p.released} {
		for _, waiting := range held {
			if !waiting.IsZero() && !floor.Before(waiting) {
				floor = waiting.Add(-time.Nanosecond)
			}
		}
	}
	out := binary.BigEndian.AppendUint64(nil, uint64(floor.UnixNano())) // #nosec G115 -- log times are after 1970
	for _, event := range events {
		out = binary.BigEndian.AppendUint64(out, uint64(event.at.UnixNano())) // #nosec G115 -- log times are after 1970
		out = append(out, event.key[:]...)
	}
	return out
}

// restore sets the saved time and keys. Keys that cannot be read are reported and left out.
func (p *position) restore(at time.Time, saved []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.newest = at
	if len(saved) == 0 {
		return nil
	}
	if (len(saved)-8)%savedSize != 0 || len(saved) < 8 {
		return errors.New("the saved event keys have a wrong length")
	}
	nanos := func(b []byte) time.Time {
		return time.Unix(0, int64(binary.BigEndian.Uint64(b))).UTC() // #nosec G115 -- written from an int64
	}
	p.floor = nanos(saved)
	for rest := saved[8:]; len(rest) > 0; rest = rest[savedSize:] {
		p.seen[eventKey(rest[8:savedSize])] = seenEvent{at: nanos(rest), delivered: true}
	}
	return nil
}
