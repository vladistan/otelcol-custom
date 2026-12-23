// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package logshapeprocessor

import (
	"regexp"
	"strings"

	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"

	"github.com/vladistan/otelcol-custom/shape/severity"
)

// stderrHintBranch is the last branch of the table. The journald receiver maps a severity from a
// priority it does not keep, and the docker stream of stderr arrives as ERROR. A journal record of a
// container with that severity, that no earlier branch found a level in, has no level of its own: a
// stderr hint alone never means an error, so the severity is cleared. A body that names an error keeps
// its severity. A line of PgBouncer, which writes its own level word, takes that level instead.
type stderrHintBranch struct{}

func newStderrHintBranch() *stderrHintBranch { return &stderrHintBranch{} }

func (*stderrHintBranch) name() string { return "stderrhint" }

func (*stderrHintBranch) claims(r *rec) bool {
	return r.lr.SeverityNumber() == plog.SeverityNumberError &&
		sourceOf(r.lr, r.res) == "journal" && (inContainer(r.res.Attributes()) || pgBouncerLevel(r) != "")
}

func (*stderrHintBranch) parse(r *rec) error {
	if word := pgBouncerLevel(r); word != "" {
		applyLevel(r.lr, wordLevel(word))
		return nil
	}
	if errorWord.MatchString(r.body) {
		return nil
	}
	applyLevel(r.lr, severity.Level{})
	return nil
}

// errorWord matches a body that names an error: one of five words, in any case, with no letter, digit
// or underscore next to it.
var errorWord = regexp.MustCompile(`(?i)\b(?:error|fatal|panic|exception|traceback)\b`)

// pgBouncerLine is the start of a PgBouncer line: the time, the zone, the process id and the level word.
var pgBouncerLine = regexp.MustCompile(`^\d{4}-\d\d-\d\d \d\d:\d\d:\d\d(?:\.\d+)? \S+ \[\d+\] (LOG|DEBUG|WARNING|ERROR|FATAL)\b`)

// pgBouncerWords maps the level words of PgBouncer to the words the severity table reads.
var pgBouncerWords = map[string]string{"LOG": "info", "DEBUG": "debug", "WARNING": "warning", "ERROR": "error", "FATAL": "fatal"}

// pgBouncerLevel returns the level word of a PgBouncer line of a record of PgBouncer, or "". The record
// is of PgBouncer when its service.name, on the resource or else on the record, holds "pgbouncer" or the
// syslog identifier of the journal entry is "pgbouncer".
func pgBouncerLevel(r *rec) string {
	m := pgBouncerLine.FindStringSubmatch(r.body)
	if m == nil {
		return ""
	}
	service := attrText(r.res.Attributes(), serviceKey)
	if service == "" {
		service = attrText(r.lr.Attributes(), serviceKey)
	}
	if !strings.Contains(strings.ToLower(service), "pgbouncer") && journalIdent(r.lr) != "pgbouncer" {
		return ""
	}
	return pgBouncerWords[m[1]]
}

// inContainer reports whether the resource names a container.
func inContainer(res pcommon.Map) bool {
	found := false
	res.Range(func(k string, _ pcommon.Value) bool {
		found = strings.HasPrefix(k, "container.")
		return !found
	})
	return found
}
