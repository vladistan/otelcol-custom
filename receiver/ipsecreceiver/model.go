// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package ipsecreceiver

// unknown marks a number the source did not give.
const unknown int64 = -1

// childSA is one child SA. Counters and times are unknown when absent.
type childSA struct {
	name, id, reqid, state string
	bytesIn, bytesOut      int64
	packetsIn, packetsOut  int64
	useIn, useOut          int64 // seconds since the last packet
	rekeyIn                int64 // seconds until rekey
	installed              int64 // seconds since install
}

// ikeSA is one IKE SA with its child SAs.
type ikeSA struct {
	conn, id, state, version string
	age, rekeyIn, reauthIn   int64 // seconds
	children                 []childSA
}

// Source names for log fields.
const (
	sourceVici      = "vici"
	sourceStatusall = "statusall"
)

// sourceError carries a short reason and no source text, so a log line or
// attribute built from it cannot leak what the source printed.
type sourceError struct {
	kind string
	// dial is set when the socket could not be opened.
	dial bool
}

func (e *sourceError) Error() string { return e.kind }
