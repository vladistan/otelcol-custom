// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package logshapeprocessor

import (
	"testing"

	"go.opentelemetry.io/collector/pdata/plog"
)

const (
	fmTrace        = "Traceback (most recent call last):\n  File \"/app/main.py\", line 7, in handler\n    run()\nValueError: bad"
	litellmTraceLn = `10:20:30 - LiteLLM Proxy:ERROR: proxy_server.py:1234 - failed`
)

func TestTraceback_PrefixedFullMessage_StacktraceStartsAtTheMarker(t *testing.T) {
	h := newHarness(t, defaultConfig())
	full := "Exception in ASGI application\n" + fmTrace

	lr, _ := h.run(input{body: "plain", attrs: map[string]any{"full_message": full}})

	if got := attrStr(t, lr.Attributes(), "exception.stacktrace"); got != fmTrace {
		t.Fatalf("exception.stacktrace = %q", got)
	}
	if got := attrStr(t, lr.Attributes(), "full_message"); got != full {
		t.Fatalf("full_message changed: %q", got)
	}
	absent(t, lr.Attributes(), "stack_trace")
}

func TestTraceback_FullMessageStartingWithTheMarker_IsTheSame(t *testing.T) {
	h := newHarness(t, defaultConfig())

	lr, _ := h.run(input{body: "plain", attrs: map[string]any{"full_message": fmTrace}})

	if got := attrStr(t, lr.Attributes(), "exception.stacktrace"); got != fmTrace {
		t.Fatalf("exception.stacktrace = %q", got)
	}
}

func TestTraceback_NoTraceback_RecordIsUnchanged(t *testing.T) {
	h := newHarness(t, defaultConfig())

	lr, _ := h.run(input{body: "plain", attrs: map[string]any{"full_message": "all fine"}})

	absent(t, lr.Attributes(), "exception.stacktrace", "stack_trace")
	if lr.Attributes().Len() != 1 {
		t.Fatalf("attributes = %v", lr.Attributes().AsRaw())
	}
}

func TestTraceback_UvicornRecord_GetsStacktraceAndKeepsItsBody(t *testing.T) {
	h := newHarness(t, defaultConfig())

	lr, _ := h.run(input{body: uvicornLine, attrs: map[string]any{"full_message": "x\n" + fmTrace}})

	if got := lr.Body().Str(); got != "GET /healthz 200" {
		t.Fatalf("body = %q", got)
	}
	if got := attrStr(t, lr.Attributes(), "exception.stacktrace"); got != fmTrace {
		t.Fatalf("exception.stacktrace = %q", got)
	}
}

func TestTraceback_LitellmRecord_GetsStacktrace(t *testing.T) {
	h := newHarness(t, defaultConfig())

	lr, _ := h.run(input{body: litellmTraceLn, attrs: map[string]any{"full_message": fmTrace}})

	if got := lr.Body().Str(); got != "failed" {
		t.Fatalf("body = %q", got)
	}
	if got := attrStr(t, lr.Attributes(), "exception.stacktrace"); got != fmTrace {
		t.Fatalf("exception.stacktrace = %q", got)
	}
}

func TestHTTPBody_LitellmAccessLine_IsMethodPathStatus(t *testing.T) {
	h := newHarness(t, defaultConfig())

	lr, _ := h.run(input{
		body:     `INFO:     203.0.113.9:4000 - "POST /chat/completions HTTP/1.1" 200 OK`,
		resource: map[string]any{"service.name": "litellm"},
	})

	if got := lr.Body().Str(); got != "POST /chat/completions 200" {
		t.Fatalf("body = %q", got)
	}
}

// A litellm journal record of a container: the body is the coloured first line, full_message holds
// the line and the traceback, and the stream gave the severity ERROR.
func TestTraceback_LitellmJournalRecordWithAColouredLine_GetsStacktraceFromTheMarker(t *testing.T) {
	line := "\x1b[92m10:20:30 - LiteLLM Proxy:ERROR\x1b[0m: proxy_server.py:1234 - Request failed"
	full := line + "\n" + fmTrace
	in := input{
		body:     line,
		attrs:    map[string]any{"log.source": "journal", "full_message": full},
		resource: map[string]any{"container.name": "litellm", "service.name": "litellm"},
	}

	lr, scope := runWithSeverity(t, in, plog.SeverityNumberError, "ERROR")

	w4Body(t, lr, "Request failed")
	w4Severity(t, lr, plog.SeverityNumberError, "ERROR")
	w4Scope(t, scope, "LiteLLM Proxy")
	if got := attrStr(t, lr.Attributes(), "exception.stacktrace"); got != fmTrace {
		t.Fatalf("exception.stacktrace = %q", got)
	}
	if got := attrStr(t, lr.Attributes(), "full_message"); got != full {
		t.Fatalf("full_message changed: %q", got)
	}
}
