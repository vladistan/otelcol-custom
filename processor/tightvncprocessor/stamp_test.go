// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package tightvncprocessor

import (
	"testing"
	"time"
)

// Log level 3 writes the time without milliseconds.
const (
	noMsIncoming = "[ 6020/ 6908] 2026-11-30 22:02:54 + Incoming rfb connection from 192.0.2.10 to port 16005"
	noMsClient   = "[ 6020/ 6908] 2026-11-30 22:02:54 ! Client #6 connected"
	noMsClosed   = "[ 6020/ 6908] 2026-11-30 22:02:54 + Connection from 192.0.2.10 has been closed for client #6"
)

func TestStamp_WithoutMillisecondsParses(t *testing.T) {
	cases := map[string]struct{ marker, body string }{
		noMsIncoming: {"+", "Incoming rfb connection from 192.0.2.10 to port 16005"},
		noMsClient:   {"!", "Client #6 connected"},
		noMsClosed:   {"+", "Connection from 192.0.2.10 has been closed for client #6"},
	}
	for line, want := range cases {
		t.Run(want.body, func(t *testing.T) {
			got := runOne(t, line)

			if v := attrString(got, "tightvnc.parse"); v != "<absent>" {
				t.Errorf("tightvnc.parse = %q, want it absent", v)
			}
			if v := got.Body().Str(); v != want.body {
				t.Errorf("body = %q, want %q", v, want.body)
			}
			if v := attrString(got, "tightvnc.marker"); v != want.marker {
				t.Errorf("marker = %q, want %q", v, want.marker)
			}
			if pid, tid := attrInt(got, "tightvnc.pid"), attrInt(got, "tightvnc.tid"); pid != 6020 || tid != 6908 {
				t.Errorf("pid/tid = %d/%d, want 6020/6908", pid, tid)
			}
		})
	}
}

func TestStamp_WithoutMillisecondsHasZeroFraction(t *testing.T) {
	got := runOne(t, noMsClient)

	want := time.Date(2026, 11, 30, 22, 2, 54, 0, time.UTC)
	if !got.Timestamp().AsTime().Equal(want) {
		t.Errorf("record time = %v, want %v", got.Timestamp().AsTime(), want)
	}
}

func TestStamp_WithoutMillisecondsIsReadInTheConfiguredZone(t *testing.T) {
	hostZone := setHostZone(t, "America/New_York")
	cfg := defaultConfig()
	cfg.TimeZone = "Local"

	got := run(t, cfg, noMsClient)

	want := time.Date(2026, 11, 30, 22, 2, 54, 0, hostZone)
	if len(got) != 1 || !got[0].Timestamp().AsTime().Equal(want) {
		t.Errorf("records = %d, want 1 at %v", len(got), want)
	}
}

func TestStamp_WithMillisecondsParsesAsBefore(t *testing.T) {
	got := runOne(t, lineIncoming)

	want := time.Date(2026, 11, 13, 20, 43, 6, 720_000_000, time.UTC)
	if !got.Timestamp().AsTime().Equal(want) {
		t.Errorf("record time = %v, want %v", got.Timestamp().AsTime(), want)
	}
	if v := got.Body().Str(); v != "Incoming rfb connection from 192.0.2.10 to port 5900" {
		t.Errorf("body = %q", v)
	}
}

func TestStamp_WithoutMillisecondsKeepsAColonSeparator(t *testing.T) {
	got := runOne(t, "[ 6020/ 6908] 2026-11-30 22:02:54 : ! Client #6 connected")

	if v := attrString(got, "tightvnc.parse"); v != "<absent>" {
		t.Errorf("tightvnc.parse = %q, want it absent", v)
	}
	if v := got.Body().Str(); v != "Client #6 connected" {
		t.Errorf("body = %q, want the message after the colon and marker", v)
	}
}

func TestStamp_WithTwoDigitFractionIsAParseFailure(t *testing.T) {
	cases := map[string]string{
		"two digits":   "[ 6020/ 6908] 2026-11-30 22:02:54:72 + tick",
		"no separator": "[ 6020/ 6908] 2026-11-30 22:02:54+ tick",
		"short second": "[ 6020/ 6908] 2026-11-30 22:02:5 + tick",
	}
	for name, line := range cases {
		t.Run(name, func(t *testing.T) {
			got := runOne(t, line)

			if v := attrString(got, "tightvnc.parse"); v != "failed" {
				t.Errorf("tightvnc.parse = %q, want failed", v)
			}
		})
	}
}
