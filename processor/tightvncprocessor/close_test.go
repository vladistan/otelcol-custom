// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package tightvncprocessor

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/processor"
	"go.opentelemetry.io/collector/processor/processortest"
)

// Every address, handle, client number and time is invented. The error lines follow the wording of the
// live close-time lines; they carry no client number.
const (
	lineConnect  = "[ 4100/ 4208] 2026-01-15 10:00:01 + Incoming rfb connection from 192.0.2.10 to port 5901"
	lineClosedA  = "[ 4100/14320] 2026-01-15 10:05:30 + Connection from 192.0.2.10 has been closed for client #0"
	lineClosedB  = "[ 4100/14320] 2026-01-15 10:05:40 + Connection from 192.0.2.10 has been closed for client #0"
	errPipeRead  = "[ 4100/14320] 2026-01-15 10:05:31 ! AnonymousPipe::read() failed (m_hRead = 000000000000012C)"
	errPipeWrite = "[ 4100/14320] 2026-01-15 10:05:32 ! AnonymousPipe::write() failed (m_hWrite = FFFFFFFFFFFFFFFF)"
	errDispatch  = "[ 4100/14320] 2026-01-15 10:05:33 ! The DesktopServerApplication dispatcher has failed with error: The Pipe's write function failed after ReadFile calling"
	errDesktop   = "[ 4100/14320] 2026-01-15 10:05:34 ! An error has been occurred in the desktop server. Application will be closed."
	errUpdate    = "[ 4100/14320] 2026-01-15 10:05:35 ! An error has been occurred while sending the UPDATE_DETECTED message from UpdateHandlerServer: Invalid pipe handle"
	errKeysym    = "[ 4100/14320] 2026-01-15 10:05:36 ! Exception while processing key event: Unknown 65027 keysym"
	errPipeCall  = "[ 4100/14320] 2026-01-15 10:05:36 ! The Pipe's write function failed after ReadFile calling"
	errReal      = "[ 4100/14320] 2026-01-15 10:05:37 ! Exception in control client thread: the pipe handle is closed"
)

var closeTimePrefixes = []string{
	"AnonymousPipe::read() failed", "AnonymousPipe::write() failed",
	"The DesktopServerApplication dispatcher has failed with error", "An error has been occurred in the desktop server",
	"An error has been occurred while sending the UPDATE_DETECTED message", "Exception while processing key event: Unknown",
	"The Pipe's write function failed after ReadFile calling",
}

func closeTimeConfig() *Config {
	cfg := utcConfig()
	cfg.CloseTimePrefixes = closeTimePrefixes
	return cfg
}

// logsFrom builds one resource of the given host and one record per body, all read from the given file.
func logsFrom(host, file string, bodies ...string) plog.Logs {
	ld := plog.NewLogs()
	rl := ld.ResourceLogs().AppendEmpty()
	rl.Resource().Attributes().PutStr("host.name", host)
	records := rl.ScopeLogs().AppendEmpty().LogRecords()
	for _, body := range bodies {
		lr := records.AppendEmpty()
		lr.Body().SetStr(body)
		lr.Attributes().PutStr("log.file.path", file)
		lr.SetObservedTimestamp(pcommon.NewTimestampFromTime(observed))
	}
	return ld
}

const (
	hostA = "host-a"
	fileA = `C:\demo\tvnserver.log`
)

func severities(t *testing.T, cfg *Config, ld plog.Logs) []string {
	t.Helper()
	var out []string
	for _, lr := range process(t, cfg, ld, processortest.NewNopSettings(component.MustNewType(typeStr))) {
		out = append(out, lr.SeverityText())
	}
	return out
}

func TestClosedLine_GivesDisconnectTheClientAddressAndTheClientId(t *testing.T) {
	got := runOne(t, lineClosedA)

	if v := attrString(got, "tightvnc.event"); v != "disconnect" {
		t.Errorf("tightvnc.event = %q, want disconnect", v)
	}
	if v := attrString(got, "client.address"); v != "192.0.2.10" {
		t.Errorf("client.address = %q, want 192.0.2.10", v)
	}
	if v := attrInt(got, "tightvnc.client.id"); v != 0 {
		t.Errorf("tightvnc.client.id = %d, want 0", v)
	}
	if got.SeverityNumber() != plog.SeverityNumberInfo {
		t.Errorf("severity = %v, want INFO", got.SeverityNumber())
	}
}

func TestClosedLine_WithoutAClientNumberGivesTheEventAndTheAddressOnly(t *testing.T) {
	got := runOne(t, stamped(" + Connection from 192.0.2.10 has been closed for client #x"))

	if v := attrString(got, "tightvnc.event"); v != "disconnect" {
		t.Errorf("tightvnc.event = %q, want disconnect", v)
	}
	if v := attrInt(got, "tightvnc.client.id"); v != -1 {
		t.Errorf("tightvnc.client.id = %d, want it absent", v)
	}
}

func TestClosedLine_TheOtherConnectionLinesStayConnect(t *testing.T) {
	for _, line := range []string{lineIncoming, lineConnected} {
		if v := attrString(runOne(t, line), "tightvnc.event"); v != "connect" {
			t.Errorf("event of %q = %q, want connect", line, v)
		}
	}
}

func TestCloseTime_EveryListedLineWithinTheWindowAfterAClosedLineIsInfo(t *testing.T) {
	lines := []string{errPipeRead, errPipeWrite, errDispatch, errDesktop, errUpdate, errKeysym, errPipeCall}

	got := severities(t, closeTimeConfig(), logsFrom(hostA, fileA, append([]string{lineClosedA}, lines...)...))

	if want := slices.Repeat([]string{"INFO"}, len(lines)+1); !slices.Equal(got, want) {
		t.Errorf("severities = %v, want %v", got, want)
	}
}

func TestCloseTime_TheLiveSequenceIsInfoAfterBothCloseLines(t *testing.T) {
	later := "[ 4100/14320] 2026-01-15 10:05:41 ! AnonymousPipe::write() failed (m_hWrite = FFFFFFFFFFFFFFFF)"

	got := severities(t, closeTimeConfig(), logsFrom(hostA, fileA, lineConnect, lineConnected, lineClosedA, errPipeRead, lineClosedB, later))

	if want := []string{"INFO", "INFO", "INFO", "INFO", "INFO", "INFO"}; !slices.Equal(got, want) {
		t.Errorf("severities = %v, want %v", got, want)
	}
}

func TestCloseTime_TheSameLineBeforeAnyCloseLineStaysError(t *testing.T) {
	got := severities(t, closeTimeConfig(), logsFrom(hostA, fileA, errPipeRead))

	if want := []string{"ERROR"}; !slices.Equal(got, want) {
		t.Errorf("severities = %v, want %v", got, want)
	}
}

func TestCloseTime_ALineOutsideTheWindowStaysError(t *testing.T) {
	cfg := closeTimeConfig()
	cfg.CloseTimeWindow = 10 * time.Second
	late := "[ 4100/14320] 2026-01-15 10:05:41 ! AnonymousPipe::read() failed (m_hRead = 000000000000012C)"

	got := severities(t, cfg, logsFrom(hostA, fileA, lineClosedA, errPipeRead, late))

	if want := []string{"INFO", "INFO", "ERROR"}; !slices.Equal(got, want) {
		t.Errorf("severities = %v, want %v", got, want)
	}
}

func TestCloseTime_ALineOfAnUnlistedPrefixStaysError(t *testing.T) {
	got := severities(t, closeTimeConfig(), logsFrom(hostA, fileA, lineClosedA, errReal))

	if want := []string{"INFO", "ERROR"}; !slices.Equal(got, want) {
		t.Errorf("severities = %v, want %v", got, want)
	}
}

func TestCloseTime_ACloseLineOfAnotherFileOrHostDoesNotCount(t *testing.T) {
	for name, closed := range map[string]plog.Logs{
		"file": logsFrom(hostA, `C:\other\tvnserver.log`, lineClosedA),
		"host": logsFrom("host-b", fileA, lineClosedA),
	} {
		t.Run(name, func(t *testing.T) {
			proc, sink := newProc(t, closeTimeConfig())
			consume(t, proc, closed)
			consume(t, proc, logsFrom(hostA, fileA, errPipeRead))

			if got := sink.severities(); !slices.Equal(got, []string{"INFO", "ERROR"}) {
				t.Errorf("severities = %v", got)
			}
		})
	}
}

func TestCloseTime_ANewConnectionAfterTheLastCloseEndsTheWindow(t *testing.T) {
	again := "[ 4100/ 4208] 2026-01-15 10:05:32 + Incoming rfb connection from 192.0.2.10 to port 5901"

	got := severities(t, closeTimeConfig(), logsFrom(hostA, fileA, lineClosedA, again, errPipeRead))

	if want := []string{"INFO", "INFO", "ERROR"}; !slices.Equal(got, want) {
		t.Errorf("severities = %v, want %v", got, want)
	}
}

func TestCloseTime_AConnectedLineBeforeTheLastCloseDoesNotEndTheWindow(t *testing.T) {
	connected := "[ 4100/ 4208] 2026-01-15 10:05:29 ! Client #0 connected"

	got := severities(t, closeTimeConfig(), logsFrom(hostA, fileA, connected, lineClosedA, errPipeRead))

	if want := []string{"INFO", "INFO", "INFO"}; !slices.Equal(got, want) {
		t.Errorf("severities = %v, want %v", got, want)
	}
}

func TestCloseTime_AConnectedLineAfterTheLastCloseEndsTheWindow(t *testing.T) {
	connected := "[ 4100/ 4208] 2026-01-15 10:05:30 ! Client #0 connected"

	got := severities(t, closeTimeConfig(), logsFrom(hostA, fileA, lineClosedA, connected, errPipeRead))

	if want := []string{"INFO", "INFO", "ERROR"}; !slices.Equal(got, want) {
		t.Errorf("severities = %v, want %v", got, want)
	}
}

func TestCloseTime_TheDefaultListIsEmptyAndLowersNothing(t *testing.T) {
	cfg := NewFactory().CreateDefaultConfig().(*Config)
	cfg.TimeZone = "UTC"

	got := severities(t, cfg, logsFrom(hostA, fileA, lineClosedA, errPipeRead))

	if len(cfg.CloseTimePrefixes) != 0 {
		t.Errorf("close_time_prefixes = %q, want empty", cfg.CloseTimePrefixes)
	}
	if want := []string{"INFO", "ERROR"}; !slices.Equal(got, want) {
		t.Errorf("severities = %v, want %v", got, want)
	}
}

func TestCloseTime_TheDefaultWindowIsThirtySeconds(t *testing.T) {
	if got := NewFactory().CreateDefaultConfig().(*Config).CloseTimeWindow; got != 30*time.Second {
		t.Errorf("close_time_window = %v, want 30s", got)
	}
}

func TestCloseTime_TheCloseStateSpansBatches(t *testing.T) {
	proc, sink := newProc(t, closeTimeConfig())

	consume(t, proc, logsFrom(hostA, fileA, lineClosedA))
	consume(t, proc, logsFrom(hostA, fileA, errPipeRead))

	if got := sink.severities(); !slices.Equal(got, []string{"INFO", "INFO"}) {
		t.Errorf("severities = %v", got)
	}
}

func TestCloseTime_TheStateIsBoundedByTheNumberOfSources(t *testing.T) {
	proc, sink := newProc(t, closeTimeConfig())
	for i := range maxClosedSources + 10 {
		consume(t, proc, logsFrom("host-"+strconv.Itoa(i), fileA, lineClosedA))
	}

	consume(t, proc, logsFrom("host-0", fileA, errPipeRead))
	consume(t, proc, logsFrom("host-"+strconv.Itoa(maxClosedSources+9), fileA, errPipeRead))

	got := sink.severities()
	if got[len(got)-2] != "ERROR" || got[len(got)-1] != "INFO" {
		t.Errorf("the oldest source was kept or the newest was lost: %v", got[len(got)-2:])
	}
}

func TestCloseTime_ASourceThatClosesAgainAndAgainDoesNotGrowTheQueue(t *testing.T) {
	var c closedSources
	at := time.Date(2026, 1, 15, 10, 0, 0, 0, time.UTC)

	for i := range 10 * maxClosedSources {
		c.closed("host-a", at.Add(time.Duration(i)*time.Second))
		if i%7 == 0 {
			c.reopened("host-a")
		}
	}

	if len(c.queue) > 2*maxClosedSources+1 {
		t.Errorf("queue holds %d entries for one source", len(c.queue))
	}
}

func TestConfig_CloseTimePrefixesRejectAnEmptyEntry(t *testing.T) {
	cfg := utcConfig()
	cfg.CloseTimePrefixes = []string{"AnonymousPipe::read() failed", ""}

	err := cfg.Validate()

	if err == nil || !strings.Contains(err.Error(), "close_time_prefixes") {
		t.Errorf("Validate = %v, want an error that names close_time_prefixes", err)
	}
}

func TestConfig_ANegativeCloseTimeWindowFailsTheValidation(t *testing.T) {
	cfg := utcConfig()
	cfg.CloseTimeWindow = -time.Second

	err := cfg.Validate()

	if err == nil || !strings.Contains(err.Error(), "close_time_window") {
		t.Errorf("Validate = %v, want an error that names close_time_window", err)
	}
}

// batchSink is the sink of the tests that send several batches to one processor.
type batchSink struct{ *consumertest.LogsSink }

func (b *batchSink) severities() []string {
	var out []string
	for _, batch := range b.AllLogs() {
		for ri := range batch.ResourceLogs().Len() {
			scopes := batch.ResourceLogs().At(ri).ScopeLogs()
			for si := range scopes.Len() {
				records := scopes.At(si).LogRecords()
				for i := range records.Len() {
					out = append(out, records.At(i).SeverityText())
				}
			}
		}
	}
	return out
}

func newProc(t *testing.T, cfg *Config) (processor.Logs, *batchSink) {
	t.Helper()
	sink := &batchSink{new(consumertest.LogsSink)}
	proc, err := NewFactory().CreateLogs(context.Background(), processortest.NewNopSettings(component.MustNewType(typeStr)), cfg, sink)
	if err != nil {
		t.Fatalf("create processor: %v", err)
	}
	return proc, sink
}

func consume(t *testing.T, proc processor.Logs, ld plog.Logs) {
	t.Helper()
	if err := proc.ConsumeLogs(context.Background(), ld); err != nil {
		t.Fatalf("consume: %v", err)
	}
}
