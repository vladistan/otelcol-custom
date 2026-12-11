// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package tightvncprocessor

import (
	"sync"
	"time"
)

// maxClosedSources bounds the sources remembered as closed; the oldest close is forgotten first.
const maxClosedSources = 1024

// closedSources remembers when a closed-connection line was last seen from each source, which is a host and
// a log file. An error line is told from the close-time errors by the time since the close of its source.
type closedSources struct {
	mu    sync.Mutex
	state map[string]closeState
	queue []closeEntry // close lines in arrival order; an entry that no longer matches state is stale
	last  uint64
}

type closeState struct {
	at  time.Time
	num uint64
}

type closeEntry struct {
	source string
	num    uint64
}

// closed notes a closed-connection line of the source, read at the time of the line.
func (c *closedSources) closed(source string, at time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.state == nil {
		c.state = map[string]closeState{}
	}
	c.last++
	c.state[source] = closeState{at: at, num: c.last}
	c.queue = append(c.queue, closeEntry{source, c.last})
	for len(c.state) > maxClosedSources {
		oldest := c.queue[0]
		c.queue = c.queue[1:]
		if c.state[oldest.source].num == oldest.num {
			delete(c.state, oldest.source)
		}
	}
	if len(c.queue) > 2*maxClosedSources {
		c.dropStale()
	}
}

// dropStale removes the queue entries that a later close or a reopen has replaced, so a source that closes
// again and again does not grow the queue.
func (c *closedSources) dropStale() {
	kept := c.queue[:0]
	for _, e := range c.queue {
		if c.state[e.source].num == e.num {
			kept = append(kept, e)
		}
	}
	c.queue = kept
}

// reopened forgets the close of the source: a new connection came after it.
func (c *closedSources) reopened(source string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.state, source)
}

// within reports whether the source closed no more than window before at.
func (c *closedSources) within(source string, at time.Time, window time.Duration) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	s, ok := c.state[source]
	if !ok {
		return false
	}
	age := at.Sub(s.at)
	return age >= 0 && age <= window
}
