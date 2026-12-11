// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package logshapeprocessor

import (
	"testing"
	"time"

	"go.opentelemetry.io/collector/pdata/plog"
)

func TestPostgres_LogLine_GivesTheTextTheLevelThePidAndTheTime(t *testing.T) {
	h := newHarness(t, defaultConfig())
	const line = "2026-11-19 22:42:20.918 UTC [815116] LOG:  deleted 0 row(s)"

	lr, _ := h.run(input{body: line, ts: recordTime})

	if lr.Body().Str() != "deleted 0 row(s)" {
		t.Errorf("body = %q", lr.Body().Str())
	}
	if lr.SeverityNumber() != plog.SeverityNumberInfo || lr.SeverityText() != "INFO" {
		t.Errorf("severity = %d %q", lr.SeverityNumber(), lr.SeverityText())
	}
	attrInt(t, lr.Attributes(), "process.pid", 815116)
	if attrStr(t, lr.Attributes(), "log.record.original") != line {
		t.Errorf("attributes = %v", lr.Attributes().AsRaw())
	}
	if want := time.Date(2026, 11, 19, 22, 42, 20, 918000000, time.UTC); !lr.Timestamp().AsTime().Equal(want) {
		t.Errorf("time = %v, want %v", lr.Timestamp().AsTime(), want)
	}
}

func TestPostgres_ErrorWithContinuationLines_KeepsDetailAndStatement(t *testing.T) {
	h := newHarness(t, defaultConfig())
	const nl = "\n"
	body := `2025-12-31 00:01:39.618 UTC [1975] ERROR:  duplicate key value violates unique constraint "t_key"` + nl +
		"2025-12-31 00:01:39.618 UTC [1975] DETAIL:  Key (id)=(1) already exists." + nl +
		"2025-12-31 00:01:39.618 UTC [1975] STATEMENT:  INSERT INTO t VALUES (1)"

	lr, _ := h.run(input{body: body})

	if want := `duplicate key value violates unique constraint "t_key" (Key (id)=(1) already exists.)`; lr.Body().Str() != want {
		t.Errorf("body = %q", lr.Body().Str())
	}
	a := lr.Attributes()
	if attrStr(t, a, "vstan.postgres.detail") != "Key (id)=(1) already exists." || attrStr(t, a, "vstan.postgres.statement") != "INSERT INTO t VALUES (1)" {
		t.Errorf("attributes = %v", a.AsRaw())
	}
	if lr.SeverityNumber() != plog.SeverityNumberError {
		t.Errorf("severity = %d", lr.SeverityNumber())
	}
}

func TestPostgres_LevelWords(t *testing.T) {
	h := newHarness(t, defaultConfig())
	for _, c := range []struct {
		level string
		num   plog.SeverityNumber
		text  string
	}{
		{"WARNING", plog.SeverityNumberWarn, "WARN"},
		{"ERROR", plog.SeverityNumberError, "ERROR"},
		{"FATAL", plog.SeverityNumberFatal, "FATAL"},
		{"NOTICE", plog.SeverityNumberInfo, "INFO"},
		{"DEBUG3", plog.SeverityNumberDebug, "DEBUG"},
	} {
		lr, _ := h.run(input{body: "2026-11-19 22:42:20.918 UTC [1] " + c.level + ":  something happened"})
		if lr.SeverityNumber() != c.num || lr.SeverityText() != c.text {
			t.Errorf("%s: %d %q, want %d %q", c.level, lr.SeverityNumber(), lr.SeverityText(), c.num, c.text)
		}
	}
}

func TestPostgres_CentralEuropeanTime_IsConvertedToUTC(t *testing.T) {
	h := newHarness(t, defaultConfig())

	lr, _ := h.run(input{body: "2026-11-19 22:42:20.918 CET [12] LOG:  checkpoint complete", ts: recordTime})

	if want := time.Date(2026, 11, 19, 21, 42, 20, 918000000, time.UTC); !lr.Timestamp().AsTime().Equal(want) {
		t.Errorf("time = %v, want %v", lr.Timestamp().AsTime(), want)
	}
}

func TestPostgres_UnknownZone_KeepsTheRecordTimeAndStillShapesTheLine(t *testing.T) {
	h := newHarness(t, defaultConfig())

	lr, _ := h.run(input{body: "2026-11-19 22:42:20.918 XYZ [12] LOG:  hello", ts: recordTime})

	if !lr.Timestamp().AsTime().Equal(recordTime) {
		t.Errorf("time = %v, want the record time", lr.Timestamp().AsTime())
	}
	if lr.Body().Str() != "hello" {
		t.Errorf("body = %q", lr.Body().Str())
	}
}

func TestPostgres_TextInFullMessage_IsReadAndMoved(t *testing.T) {
	h := newHarness(t, defaultConfig())
	const line = "2026-11-19 22:42:20.918 UTC [7] LOG:  from the attribute"

	lr, _ := h.run(input{body: "", attrs: map[string]any{"full_message": line}})

	if lr.Body().Str() != "from the attribute" {
		t.Errorf("body = %q", lr.Body().Str())
	}
	absent(t, lr.Attributes(), "full_message")
	if attrStr(t, lr.Attributes(), "log.record.original") != line {
		t.Errorf("attributes = %v", lr.Attributes().AsRaw())
	}
}

func TestPostgres_ExtractDetailsOff_WritesNoDetailAttributes(t *testing.T) {
	cfg := defaultConfig()
	cfg.Postgres.ExtractDetails = false
	h := newHarness(t, cfg)
	const nl = "\n"
	body := "2025-12-31 00:01:39.618 UTC [1] ERROR:  bad" + nl + "2025-12-31 00:01:39.618 UTC [1] HINT:  try again"

	lr, _ := h.run(input{body: body})

	absent(t, lr.Attributes(), "vstan.postgres.hint", "vstan.postgres.detail")
}

func TestPostgres_RewriteOff_KeepsTheBody(t *testing.T) {
	cfg := defaultConfig()
	cfg.Postgres.RewriteMessages = false
	h := newHarness(t, cfg)
	const line = "2026-11-19 22:42:20.918 UTC [7] LOG:  keep me"

	lr, _ := h.run(input{body: line})

	if lr.Body().Str() != line {
		t.Errorf("body = %q", lr.Body().Str())
	}
}

func TestPostgres_ALineThatIsNotPostgres_IsNotClaimed(t *testing.T) {
	h := newHarness(t, defaultConfig())

	lr, _ := h.run(input{body: "2026-11-19 22:42:20 something else entirely, no pid and no level"})

	if lr.Attributes().Len() != 0 {
		t.Errorf("attributes = %v", lr.Attributes().AsRaw())
	}
	if got := h.counter(unmatchedMetric, "source"); got["none"] != 1 {
		t.Errorf("unmatched = %v", got)
	}
}

func TestPostgres_AStatementLineAlone_GivesTheTextInfoThePidAndTheStatement(t *testing.T) {
	h := newHarness(t, defaultConfig())
	const line = "2026-01-01 00:00:00.000 UTC [123] STATEMENT:  select 1"

	lr, _ := h.run(input{body: line, ts: recordTime})

	if lr.Body().Str() != "select 1" {
		t.Errorf("body = %q", lr.Body().Str())
	}
	if lr.SeverityNumber() != plog.SeverityNumberInfo || lr.SeverityText() != "INFO" {
		t.Errorf("severity = %d %q", lr.SeverityNumber(), lr.SeverityText())
	}
	a := lr.Attributes()
	attrInt(t, a, "process.pid", 123)
	if attrStr(t, a, "vstan.postgres.statement") != "select 1" || attrStr(t, a, "log.record.original") != line {
		t.Errorf("attributes = %v", a.AsRaw())
	}
	if want := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC); !lr.Timestamp().AsTime().Equal(want) {
		t.Errorf("time = %v, want %v", lr.Timestamp().AsTime(), want)
	}
	if got := h.counter(parseFailedMetric, "format"); got["postgres"] != 0 {
		t.Errorf("parse_failed = %v", got)
	}
}

func TestPostgres_ADetailHintOrContextLineAlone_GivesTheTextAndNoSeverity(t *testing.T) {
	for _, c := range []struct{ word, key string }{
		{"DETAIL", "vstan.postgres.detail"}, {"HINT", "vstan.postgres.hint"}, {"CONTEXT", "vstan.postgres.context"},
	} {
		t.Run(c.word, func(t *testing.T) {
			h := newHarness(t, defaultConfig())
			line := "2025-12-31 00:01:39.618 UTC [1975] " + c.word + ":  Key (id)=(1) violates the constraint."

			lr, _ := h.run(input{body: line})

			if lr.Body().Str() != "Key (id)=(1) violates the constraint." {
				t.Errorf("body = %q", lr.Body().Str())
			}
			if lr.SeverityNumber() != plog.SeverityNumberUnspecified || lr.SeverityText() != "" {
				t.Errorf("severity = %d %q", lr.SeverityNumber(), lr.SeverityText())
			}
			a := lr.Attributes()
			attrInt(t, a, "process.pid", 1975)
			if attrStr(t, a, c.key) != "Key (id)=(1) violates the constraint." || attrStr(t, a, "log.record.original") != line {
				t.Errorf("attributes = %v", a.AsRaw())
			}
			if got := h.counter(parseFailedMetric, "format"); got["postgres"] != 0 {
				t.Errorf("parse_failed = %v", got)
			}
		})
	}
}

func TestPostgres_AStandaloneLine_WritesOnlyItsOwnKindAttribute(t *testing.T) {
	h := newHarness(t, defaultConfig())

	lr, _ := h.run(input{body: "2025-12-31 00:01:39.618 UTC [1] HINT:  try again"})

	absent(t, lr.Attributes(), "vstan.postgres.detail", "vstan.postgres.statement", "vstan.postgres.context")
}

func TestPostgres_AStandaloneLine_FollowsTheOptions(t *testing.T) {
	cfg := defaultConfig()
	cfg.Postgres.ExtractDetails = false
	cfg.Postgres.AdjustSeverity = false
	cfg.Postgres.RewriteMessages = false
	h := newHarness(t, cfg)
	const line = "2025-12-31 00:01:39.618 UTC [1] STATEMENT:  select 1"

	lr, _ := h.run(input{body: line})

	absent(t, lr.Attributes(), "vstan.postgres.statement")
	if lr.SeverityNumber() != plog.SeverityNumberUnspecified || lr.Body().Str() != line {
		t.Errorf("severity = %d, body = %q", lr.SeverityNumber(), lr.Body().Str())
	}
}

func TestPostgres_AStandaloneLineInFullMessage_IsReadAndMoved(t *testing.T) {
	h := newHarness(t, defaultConfig())
	const line = "2025-12-31 00:01:39.618 UTC [9] STATEMENT:  select 2"

	lr, _ := h.run(input{body: "", attrs: map[string]any{"full_message": line}})

	absent(t, lr.Attributes(), "full_message")
	if lr.Body().Str() != "select 2" || attrStr(t, lr.Attributes(), "log.record.original") != line {
		t.Errorf("body = %q, attributes = %v", lr.Body().Str(), lr.Attributes().AsRaw())
	}
}

func TestPostgres_AMultiLineBodyThatStartsWithAStandaloneLine_IsShapedByItsFirstLine(t *testing.T) {
	h := newHarness(t, defaultConfig())
	const nl = "\n"
	body := "2025-12-31 00:01:39.618 UTC [5] CONTEXT:  while updating tuple" + nl +
		"2025-12-31 00:01:39.618 UTC [5] STATEMENT:  update t set a = 1" + nl +
		"2025-12-31 00:01:39.618 UTC [5] HINT:  vacuum"

	lr, _ := h.run(input{body: body})

	if lr.Body().Str() != "while updating tuple" {
		t.Errorf("body = %q", lr.Body().Str())
	}
	a := lr.Attributes()
	if attrStr(t, a, "vstan.postgres.context") != "while updating tuple" || attrStr(t, a, "vstan.postgres.statement") != "update t set a = 1" || attrStr(t, a, "vstan.postgres.hint") != "vacuum" {
		t.Errorf("attributes = %v", a.AsRaw())
	}
	if lr.SeverityNumber() != plog.SeverityNumberUnspecified {
		t.Errorf("severity = %d, want none for a CONTEXT first line", lr.SeverityNumber())
	}
}

func TestPostgres_AMainLineWithContinuationLines_StillGivesTheLevelOfTheMainLine(t *testing.T) {
	h := newHarness(t, defaultConfig())
	const nl = "\n"
	body := "2025-12-31 00:01:39.618 UTC [1] ERROR:  bad" + nl + "2025-12-31 00:01:39.618 UTC [1] STATEMENT:  select 1"

	lr, _ := h.run(input{body: body})

	if lr.Body().Str() != "bad" || lr.SeverityNumber() != plog.SeverityNumberError {
		t.Errorf("body = %q, severity = %d", lr.Body().Str(), lr.SeverityNumber())
	}
}

func TestPostgres_ALineThatIsAStandaloneKindWithNoText_IsNotShaped(t *testing.T) {
	h := newHarness(t, defaultConfig())
	const line = "2025-12-31 00:01:39.618 UTC [1] STATEMENT:"

	lr, _ := h.run(input{body: line})

	if lr.Body().Str() != line || lr.Attributes().Len() != 0 {
		t.Errorf("record changed: %q %v", lr.Body().Str(), lr.Attributes().AsRaw())
	}
}

// QUERY and LOCATION lines, csvlog and another log_line_prefix are not shaped, before or after this change.
func TestPostgres_QueryLocationCsvAndOtherPrefixLines_AreLeftAsTheyWere(t *testing.T) {
	for name, line := range map[string]string{
		"query":    "2025-12-31 00:01:39.618 UTC [1975] QUERY:  select 1 from demo where id = 4",
		"location": "2025-12-31 00:01:39.618 UTC [1975] LOCATION:  exec_simple_query, postgres.c:1234",
		"csvlog":   `2025-12-31 00:01:39.618 UTC,"demo","appdb",1975,"192.0.2.5:5432",65f0.7b7,1,"SELECT",2025-12-31 00:00:00 UTC,3/4,0,LOG,00000,"statement: select 1",,,,,,,,,"psql"`,
		"prefix":   "2025-12-31 00:01:39 UTC:192.0.2.5(5432):demo@appdb:[1975]:STATEMENT:  select 1",
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, defaultConfig())

			lr, _ := h.run(input{body: line})

			if lr.Body().Str() != line || lr.Attributes().Len() != 0 {
				t.Errorf("record changed: %q %v", lr.Body().Str(), lr.Attributes().AsRaw())
			}
			if got := h.counter(parseFailedMetric, "format"); got["postgres"] != 0 {
				t.Errorf("parse_failed = %v", got)
			}
		})
	}
}
