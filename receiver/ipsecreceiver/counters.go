// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package ipsecreceiver

import "go.opentelemetry.io/collector/pdata/pcommon"

type counterState struct {
	last  int64
	start pcommon.Timestamp
}

// counterTracker remembers the last value and start of each cumulative
// series, so a counter that drops restarts its sum instead of going negative.
type counterTracker struct {
	series map[string]counterState
	seen   map[string]struct{}
}

func newCounterTracker() *counterTracker {
	return &counterTracker{series: map[string]counterState{}, seen: map[string]struct{}{}}
}

// startFor returns the start timestamp of a series for value v. A new series
// starts at natural; a value below the last one restarts at now.
func (t *counterTracker) startFor(key string, v int64, natural, now pcommon.Timestamp) pcommon.Timestamp {
	t.seen[key] = struct{}{}
	st, ok := t.series[key]
	switch {
	case !ok:
		st = counterState{start: natural}
	case v < st.last:
		st.start = now
	}
	st.last = v
	t.series[key] = st
	return st.start
}

// prune forgets series not seen since the last prune.
func (t *counterTracker) prune() {
	for k := range t.series {
		if _, ok := t.seen[k]; !ok {
			delete(t.series, k)
		}
	}
	t.seen = map[string]struct{}{}
}
