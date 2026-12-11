// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package logshapeprocessor

import (
	"testing"

	"go.opentelemetry.io/collector/pdata/plog"
)

func textConfig(on bool) *Config {
	cfg := defaultConfig()
	cfg.Branches = nil
	cfg.NormalizeSeverityText = on
	return cfg
}

func TestNormalizeSeverityText_CaseAndWarning(t *testing.T) {
	for _, tt := range []struct {
		in, want string
		num      plog.SeverityNumber
	}{
		{"info", "INFO", plog.SeverityNumberInfo},
		{"Info", "INFO", plog.SeverityNumberInfo},
		{"Warning", "WARN", plog.SeverityNumberWarn},
		{"WARNING", "WARN", plog.SeverityNumberWarn},
		{"warn", "WARN", plog.SeverityNumberWarn},
		{"ERROR", "ERROR", plog.SeverityNumberError},
		{"", "", plog.SeverityNumberInfo},
		{"chatty", "CHATTY", plog.SeverityNumberUnspecified},
	} {
		t.Run(tt.in, func(t *testing.T) {
			h := newHarness(t, textConfig(true))
			ld := lineRecord("svc", "plain body", tt.num, nil)
			ld.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(0).SetSeverityText(tt.in)

			out := flatten(h.runBatch(ld))

			if len(out) != 1 || out[0].severityText != tt.want || out[0].severity != tt.num {
				t.Errorf("got %+v, want text %q number %d", out, tt.want, tt.num)
			}
		})
	}
}

func TestNormalizeSeverityText_OffLeavesTheOutputUnchanged(t *testing.T) {
	mk := func() plog.Logs {
		ld := lineRecord("svc", "plain body", plog.SeverityNumberWarn, nil)
		ld.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(0).SetSeverityText("Warning")
		return ld
	}
	h := newHarness(t, textConfig(false))

	out := flatten(h.runBatch(mk()))

	if len(out) != 1 || out[0].severityText != "Warning" {
		t.Errorf("option off changed the text: %+v", out)
	}
}

func TestNormalizeSeverityText_DefaultIsOff(t *testing.T) {
	if defaultConfig().NormalizeSeverityText {
		t.Error("normalize_severity_text must default to false")
	}
}

func TestNormalizeSeverityText_BranchAndLineSeveritiesStillWork(t *testing.T) {
	on := defaultConfig()
	on.NormalizeSeverityText = true
	on.SeverityFromLine.Services = []string{lineService}
	off := defaultConfig()
	off.SeverityFromLine.Services = []string{lineService}

	num, text := levelOf(t, newHarness(t, on), lineRecord(lineService, `lvl="Warning" msg=x`, plog.SeverityNumberUnspecified, nil))
	if num != plog.SeverityNumberWarn || text != "WARN" {
		t.Errorf("line severity = %d %q", num, text)
	}
	line := "INFO:     127.0.0.1:5000 - \"GET /health HTTP/1.1\" 200 OK"
	numOn, textOn := levelOf(t, newHarness(t, on), lineRecord("svc", line, plog.SeverityNumberUnspecified, nil))
	numOff, textOff := levelOf(t, newHarness(t, off), lineRecord("svc", line, plog.SeverityNumberUnspecified, nil))
	if numOn != numOff || textOn != textOff || textOn != "INFO" {
		t.Errorf("branch severity on %d %q, off %d %q", numOn, textOn, numOff, textOff)
	}
}
