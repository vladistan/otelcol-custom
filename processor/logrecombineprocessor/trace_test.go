// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package logrecombineprocessor

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/processor/processortest"
)

const (
	streamAttr  = "log.file.path"
	pyHeader    = "Traceback (most recent call last):"
	pyFile      = `  File "/app/main.py", line 7, in handler`
	pyCode      = `    result = run(request)`
	pyCaret     = `             ^^^^^^^^^^^^`
	pyFinal     = `ValueError: bad input`
	errorNumber = 17
)

// traceRow is one record of the traceback tests.
type traceRow struct {
	stream string
	text   string
	sev    int
	scope  string
}

func (r traceRow) logs() plog.Logs {
	ld := plog.NewLogs()
	sl := ld.ResourceLogs().AppendEmpty().ScopeLogs().AppendEmpty()
	sl.Scope().SetName(r.scope)
	rec := sl.LogRecords().AppendEmpty()
	rec.Body().SetStr(r.text)
	rec.Attributes().PutStr(streamAttr, r.stream)
	if r.sev > 0 {
		rec.SetSeverityNumber(plog.SeverityNumber(r.sev))
		rec.SetSeverityText("ERROR")
	}
	return ld
}

func traceConfig(on bool, mutate func(*Config)) *Config {
	cfg := createDefaultConfig().(*Config)
	cfg.SourceIdentifier = "attributes." + streamAttr
	cfg.ContainerIdentifier = ""
	cfg.TracebackJoin = on
	cfg.GapTimeout = time.Second
	cfg.MaxTimeout = 10 * time.Second
	if mutate != nil {
		mutate(cfg)
	}
	return cfg
}

// runTrace sends the rows, one call each, and returns the records after shutdown.
func runTrace(t *testing.T, cfg *Config, rows ...traceRow) []plog.LogRecord {
	t.Helper()
	require.NoError(t, cfg.Validate())
	sink := &recordSink{}
	p, err := newLogsProcessor(processortest.NewNopSettings(component.MustNewType(typeStr)), cfg, sink)
	require.NoError(t, err)
	for _, r := range rows {
		require.NoError(t, p.ConsumeLogs(context.Background(), r.logs()))
	}
	require.NoError(t, p.Shutdown(context.Background()))
	return sink.records()
}

func stack(rec plog.LogRecord) string {
	v, _ := rec.Attributes().Get("exception.stacktrace")
	return v.Str()
}

func backendRows() []traceRow {
	return []traceRow{
		{"s1", "GET /api/healthz/ 500", errorNumber, ""},
		{"s1", "Exception in ASGI application", errorNumber, ""},
		{"s1", pyHeader, 0, ""},
		{"s1", pyFile, 0, ""},
		{"s1", pyCode, 0, ""},
		{"s1", pyCaret, 0, ""},
	}
}

func TestTraceback_BackendRequest_GivesThreeRecordsAndTheJoinedOneIsError(t *testing.T) {
	got := runTrace(t, traceConfig(true, nil), backendRows()...)

	require.Len(t, got, 3)
	assert.Equal(t, "GET /api/healthz/ 500", got[0].Body().Str())
	assert.Equal(t, "Exception in ASGI application", got[1].Body().Str())
	assert.Equal(t, plog.SeverityNumber(errorNumber), got[2].SeverityNumber())
	assert.Equal(t, "ERROR", got[2].SeverityText())
	assert.Equal(t, pyHeader, got[2].Body().Str())
	assert.Equal(t, strings.Join([]string{pyHeader, pyFile, pyCode, pyCaret}, "\n"), stack(got[2]))
	assert.Empty(t, stack(got[0]))
	assert.Empty(t, stack(got[1]))
}

func TestTraceback_FinalExceptionLine_JoinsTheRecord(t *testing.T) {
	rows := append(backendRows(), traceRow{"s1", pyFinal, 0, ""})
	got := runTrace(t, traceConfig(true, nil), rows...)

	require.Len(t, got, 3)
	assert.True(t, strings.HasSuffix(stack(got[2]), "\n"+pyFinal))
}

func TestTraceback_OptionOff_RecordsStayAsTheyArrive(t *testing.T) {
	rows := backendRows()
	got := runTrace(t, traceConfig(false, nil), rows...)

	require.Len(t, got, len(rows))
	for i, r := range rows {
		assert.Equal(t, r.text, got[i].Body().Str())
		assert.Equal(t, plog.SeverityNumber(r.sev), got[i].SeverityNumber())
		assert.Empty(t, stack(got[i]))
	}
}

func TestTraceback_NoPrecedingError_KeepsSeverityZero(t *testing.T) {
	got := runTrace(t, traceConfig(true, nil),
		traceRow{"s1", "started", 9, ""},
		traceRow{"s1", pyHeader, 0, ""},
		traceRow{"s1", pyFile, 0, ""},
	)

	require.Len(t, got, 2)
	assert.Equal(t, plog.SeverityNumberUnspecified, got[1].SeverityNumber())
	assert.Equal(t, pyHeader+"\n"+pyFile, stack(got[1]))
}

func TestTraceback_ErrorOfAnotherStream_IsNotTheLink(t *testing.T) {
	got := runTrace(t, traceConfig(true, nil),
		traceRow{"s2", "boom", errorNumber, ""},
		traceRow{"s1", pyHeader, 0, ""},
		traceRow{"s1", pyFile, 0, ""},
	)

	require.Len(t, got, 2)
	for _, r := range got {
		if r.Body().Str() == pyHeader {
			assert.Equal(t, plog.SeverityNumberUnspecified, r.SeverityNumber())
		}
	}
}

func TestTraceback_LineAfterTheGap_StartsItsOwnRecord(t *testing.T) {
	cfg := traceConfig(true, func(c *Config) { c.GapTimeout = 30 * time.Millisecond })
	sink := &recordSink{}
	p, err := newLogsProcessor(processortest.NewNopSettings(component.MustNewType(typeStr)), cfg, sink)
	require.NoError(t, err)
	send := func(r traceRow) { require.NoError(t, p.ConsumeLogs(context.Background(), r.logs())) }

	send(traceRow{"s1", "failed", errorNumber, ""})
	send(traceRow{"s1", pyHeader, 0, ""})
	time.Sleep(80 * time.Millisecond)
	send(traceRow{"s1", pyFile, 0, ""})
	require.NoError(t, p.Shutdown(context.Background()))

	got := sink.records()
	require.Len(t, got, 3)
	assert.Equal(t, pyFile, got[2].Body().Str())
	assert.Empty(t, stack(got[1]))
	assert.Equal(t, plog.SeverityNumberUnspecified, got[2].SeverityNumber())
}

func TestTraceback_ErrorOlderThanTheGap_IsNoLink(t *testing.T) {
	cfg := traceConfig(true, func(c *Config) { c.GapTimeout = 30 * time.Millisecond })
	sink := &recordSink{}
	p, err := newLogsProcessor(processortest.NewNopSettings(component.MustNewType(typeStr)), cfg, sink)
	require.NoError(t, err)
	send := func(r traceRow) { require.NoError(t, p.ConsumeLogs(context.Background(), r.logs())) }

	send(traceRow{"s1", "failed", errorNumber, ""})
	time.Sleep(80 * time.Millisecond)
	send(traceRow{"s1", pyHeader, 0, ""})
	send(traceRow{"s1", pyFile, 0, ""})
	require.NoError(t, p.Shutdown(context.Background()))

	got := sink.records()
	require.Len(t, got, 2)
	assert.Equal(t, plog.SeverityNumberUnspecified, got[1].SeverityNumber())
}

func TestTraceback_OptionDefaultsOffAndValidates(t *testing.T) {
	assert.False(t, createDefaultConfig().(*Config).TracebackJoin)
	cfg := traceConfig(true, func(c *Config) { c.MaxTextSize = 0 })
	assert.Error(t, cfg.Validate())
}

// goStack returns one ERROR row and 14 continuation rows: 7 function and file pairs.
func goStack() []traceRow {
	rows := []traceRow{{"g1", "request failed", errorNumber, "example.org/mod/app"}}
	for i := 1; i <= 7; i++ {
		rows = append(rows,
			traceRow{"g1", fmt.Sprintf("example.org/mod/pkg%d.(*Server).Handle%d", i, i), 0, ""},
			traceRow{"g1", fmt.Sprintf("\t/build/example.org/mod@v1.2.3/file%d.go:%d", i, 40+i), 0, ""},
		)
	}
	return rows
}

func TestGoStack_FifteenRowsJoinIntoOneRecord(t *testing.T) {
	rows := goStack()
	got := runTrace(t, traceConfig(true, nil), rows...)

	require.Len(t, got, 1)
	assert.Equal(t, "request failed", got[0].Body().Str())
	assert.Equal(t, plog.SeverityNumber(errorNumber), got[0].SeverityNumber())
	var want []string
	for _, r := range rows[1:] {
		want = append(want, r.text)
	}
	assert.Equal(t, strings.Join(want, "\n"), stack(got[0]))
}

func TestGoStack_JoinedRecordKeepsTheErrorTextOfTheErrorRow(t *testing.T) {
	cfg := traceConfig(true, nil)
	require.NoError(t, cfg.Validate())
	sink := &recordSink{}
	p, err := newLogsProcessor(processortest.NewNopSettings(component.MustNewType(typeStr)), cfg, sink)
	require.NoError(t, err)
	for i, r := range goStack() {
		ld := r.logs()
		if i == 0 {
			ld.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(0).Attributes().PutStr("exception.message", "dial failed: connection refused")
		}
		require.NoError(t, p.ConsumeLogs(context.Background(), ld))
	}
	require.NoError(t, p.Shutdown(context.Background()))

	got := sink.records()
	require.Len(t, got, 1)
	msg, ok := got[0].Attributes().Get("exception.message")
	require.True(t, ok, "exception.message was lost in the join")
	assert.Equal(t, "dial failed: connection refused", msg.Str())
	assert.Equal(t, "request failed", got[0].Body().Str())
	assert.NotEmpty(t, stack(got[0]))
}

func TestGoStack_OptionOff_FifteenRecordsStay(t *testing.T) {
	got := runTrace(t, traceConfig(false, nil), goStack()...)

	require.Len(t, got, 15)
	assert.Equal(t, plog.SeverityNumberUnspecified, got[1].SeverityNumber())
	assert.Empty(t, stack(got[0]))
}

func TestGoStack_FunctionLineWithoutAFileLine_IsItsOwnRecord(t *testing.T) {
	rows := append(goStack()[:3], traceRow{"g1", "example.org/mod/pkg9.Lone", 0, ""}, traceRow{"g1", "next line", 0, ""})
	got := runTrace(t, traceConfig(true, nil), rows...)

	require.Len(t, got, 3)
	assert.Equal(t, "request failed", got[0].Body().Str())
	assert.Contains(t, stack(got[0]), "file1.go:41")
	assert.Equal(t, "example.org/mod/pkg9.Lone", got[1].Body().Str())
	assert.Empty(t, stack(got[1]))
	assert.Equal(t, "next line", got[2].Body().Str())
}

func TestGoStack_RowWithScopeOrSeverity_IsNotAContinuation(t *testing.T) {
	rows := goStack()[:3]
	rows = append(rows,
		traceRow{"g1", "example.org/mod/pkg2.Func", 0, "example.org/mod/app"},
		traceRow{"g1", "\t/build/example.org/mod@v1.2.3/file2.go:9", 0, ""},
		traceRow{"g1", "example.org/mod/pkg3.Func", 9, ""},
		traceRow{"g1", "\t/build/example.org/mod@v1.2.3/file3.go:9", 0, ""},
	)
	got := runTrace(t, traceConfig(true, nil), rows...)

	assert.Equal(t, 5, len(got))
	assert.Equal(t, "example.org/mod/pkg2.Func", got[1].Body().Str())
	assert.Equal(t, "example.org/mod/pkg3.Func", got[3].Body().Str())
}

func TestGoStack_ErrorRowWithoutContinuations_PassesUnchanged(t *testing.T) {
	got := runTrace(t, traceConfig(true, nil), traceRow{"g1", "plain failure", errorNumber, ""})

	require.Len(t, got, 1)
	assert.Equal(t, "plain failure", got[0].Body().Str())
	assert.Empty(t, stack(got[0]))
}
