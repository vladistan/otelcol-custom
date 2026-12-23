// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package logshapeprocessor

import (
	"testing"

	"go.opentelemetry.io/collector/pdata/plog"
)

// Every line is invented; the connection ids, users and addresses are made up and the addresses are
// from the documentation range. The journal row has the stored severity ERROR that the stderr stream
// gives, as the rows of a pgbouncer container have.
const (
	pgbClosing = "2026-01-01 00:00:00.000 UTC [1] LOG C-0x7f0000000001: appdb/appuser@192.0.2.10:50000 closing because: client close request (age=0s)"
	pgbLogin   = "2026-01-01 00:00:00.000 UTC [1] LOG C-0x7f0000000002: appdb/appuser@192.0.2.10:50001 login attempt: db=appdb user=appuser tls=no replication=no"
	pgbStats   = "2026-01-01 00:00:00.000 UTC [1] LOG stats: 0 xacts/s, 0 queries/s, in 0 B/s, out 0 B/s, xact 0 us, query 0 us, wait 0 us"
	pgbDebug   = "2026-01-01 00:00:00.000 UTC [1] DEBUG C-0x7f0000000004: appdb/appuser@192.0.2.10:50002 pause client"
	pgbWarning = "2026-01-01 00:00:00.000 UTC [1] WARNING pooler error: no such database: appdb"
	pgbError   = "2026-01-01 00:00:00.000 UTC [1] ERROR S-0x7f0000000003: appdb/appuser@192.0.2.20:5432 server login failed: password authentication failed"
	pgbFatal   = "2026-01-01 00:00:00.000 UTC [1] FATAL cannot open the unix socket"
)

func pgbouncerRow(body, service string) input {
	return input{
		body:     body,
		attrs:    map[string]any{"log.source": "journal"},
		resource: map[string]any{"container.id": "5d1c0b7e9a42", "container.name": service, "service.name": service},
	}
}

func TestPgBouncer_JournalRowTakesThePoolersOwnLevelWord(t *testing.T) {
	for _, tc := range []struct {
		line string
		num  plog.SeverityNumber
		text string
	}{
		{pgbClosing, plog.SeverityNumberInfo, "INFO"},
		{pgbLogin, plog.SeverityNumberInfo, "INFO"},
		{pgbStats, plog.SeverityNumberInfo, "INFO"},
		{pgbDebug, plog.SeverityNumberDebug, "DEBUG"},
		{pgbWarning, plog.SeverityNumberWarn, "WARN"},
		{pgbError, plog.SeverityNumberError, "ERROR"},
		{pgbFatal, plog.SeverityNumberFatal, "FATAL"},
	} {
		lr, _ := runWithSeverity(t, pgbouncerRow(tc.line, "stack-pgbouncer-1"), plog.SeverityNumberError, "ERROR")

		w4Severity(t, lr, tc.num, tc.text)
	}
}

func TestPgBouncer_TheTextIsKept(t *testing.T) {
	lr, _ := runWithSeverity(t, pgbouncerRow(pgbClosing, "stack-pgbouncer-1"), plog.SeverityNumberError, "ERROR")

	w4Body(t, lr, pgbClosing)
}

func TestPgBouncer_ARowWithNoContainerKeysTakesTheLevelToo(t *testing.T) {
	in := pgbouncerRow(pgbWarning, "stack-pgbouncer-1")
	in.resource = map[string]any{"service.name": "stack-pgbouncer-1"}

	lr, _ := runWithSeverity(t, in, plog.SeverityNumberError, "ERROR")

	w4Severity(t, lr, plog.SeverityNumberWarn, "WARN")
}

func TestPgBouncer_TheJournalIdentifierNamesThePoolerWhenTheServiceDoesNot(t *testing.T) {
	in := pgbouncerRow(pgbStats, "stack-db-1")
	in.body = ""
	in.bodyMap = map[string]any{"MESSAGE": pgbStats, "SYSLOG_IDENTIFIER": "pgbouncer"}

	lr, _ := runWithSeverity(t, in, plog.SeverityNumberError, "ERROR")

	w4Severity(t, lr, plog.SeverityNumberInfo, "INFO")
}

func TestPgBouncer_ARowOfAnotherServiceWithTheSameShapeKeepsToday(t *testing.T) {
	lr, _ := runWithSeverity(t, pgbouncerRow(pgbClosing, "stack-web-1"), plog.SeverityNumberError, "ERROR")

	w4Severity(t, lr, plog.SeverityNumberUnspecified, "")
}

func TestPgBouncer_ARowThatIsNotOfTheJournalKeepsItsSeverity(t *testing.T) {
	in := pgbouncerRow(pgbWarning, "stack-pgbouncer-1")
	in.attrs["log.source"] = "docker"

	lr, _ := runWithSeverity(t, in, plog.SeverityNumberInfo, "INFO")

	w4Severity(t, lr, plog.SeverityNumberInfo, "INFO")
}

func TestPgBouncer_ALevelWordWinsOverAnErrorWordInTheLine(t *testing.T) {
	line := "2026-01-01 00:00:00.000 UTC [1] LOG C-0x7f0000000005: appdb/appuser@192.0.2.10:50003 closing because: server error (age=0s)"

	lr, _ := runWithSeverity(t, pgbouncerRow(line, "stack-pgbouncer-1"), plog.SeverityNumberError, "ERROR")

	w4Severity(t, lr, plog.SeverityNumberInfo, "INFO")
}

func TestPgBouncer_ALineWithNoLevelWordKeepsToday(t *testing.T) {
	lr, _ := runWithSeverity(t, pgbouncerRow("2026-01-01 00:00:00.000 UTC [1] shutting down", "stack-pgbouncer-1"), plog.SeverityNumberError, "ERROR")

	w4Severity(t, lr, plog.SeverityNumberUnspecified, "")
}
