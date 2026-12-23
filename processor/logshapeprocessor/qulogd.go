// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// cspell:ignore qulogd qlogd qnap

package logshapeprocessor

import (
	"errors"
	"strings"
)

const (
	qulogdService   = "qulogd"
	qlogdService    = "qlogd"
	qulogdEventTag  = "event log: "
	qulogdConnTag   = "conn log: "
	qulogdEmpty     = "---"
	qulogdConnected = ": Connected."
	qulogdGone      = ": Disconnected."
)

// The labels of each row type, in the order the daemon writes them. The last one holds free text, so it
// runs to the end of the row.
var (
	qulogdEventLabels = []string{"Users", "Source IP", "Computer name", "Application", "Category", "Content"}
	qulogdConnLabels  = []string{"Users", "Source IP", "Computer name", "Connection type", "Accessed resources", "Action"}
)

// qulogdBranch shapes the rows of the QNAP QuLog daemon (service name qulogd or qlogd): "event log: " rows and "conn log: " rows, each a
// list of "Label: value" fields. The severity stays as the syslog priority set it.
type qulogdBranch struct{}

func newQulogdBranch() *qulogdBranch { return &qulogdBranch{} }

func (*qulogdBranch) name() string { return "qulogd" }

func (*qulogdBranch) claims(r *rec) bool {
	if !strings.HasPrefix(r.body, qulogdEventTag) && !strings.HasPrefix(r.body, qulogdConnTag) {
		return false
	}
	v, ok := r.res.Attributes().Get(serviceKey)
	if !ok {
		v, ok = r.lr.Attributes().Get(serviceKey)
	}
	return ok && (v.Str() == qulogdService || v.Str() == qlogdService)
}

// qulogdFields splits a row into its labelled values, or reports false when a label is missing or out of order.
func qulogdFields(text string, labels []string) ([]string, bool) {
	// The daemon writes the first label without its colon ("Users alice"); other senders keep it.
	rest, ok := strings.CutPrefix(text, labels[0]+":")
	if !ok {
		rest, ok = strings.CutPrefix(text, labels[0])
	}
	if !ok || !strings.HasPrefix(rest, " ") {
		return nil, false
	}
	rest = rest[1:]
	out := make([]string, 0, len(labels))
	for _, next := range labels[1:] {
		sep := ", " + next + ": "
		i := strings.Index(rest, sep)
		if i < 0 {
			return nil, false
		}
		out = append(out, rest[:i])
		rest = rest[i+len(sep):]
	}
	return append(out, rest), true
}

// qulogdValue is a field value, or "" for an empty one.
func qulogdValue(v string) string {
	if v = strings.TrimSpace(v); v == qulogdEmpty {
		return ""
	}
	return v
}

func (*qulogdBranch) parse(r *rec) error {
	isEvent := strings.HasPrefix(r.body, qulogdEventTag)
	labels, tag := qulogdConnLabels, qulogdConnTag
	if isEvent {
		labels, tag = qulogdEventLabels, qulogdEventTag
	}
	f, ok := qulogdFields(strings.TrimPrefix(r.body, tag), labels)
	if !ok {
		return errors.New("not a qulogd row")
	}
	user, ip, computer := qulogdValue(f[0]), qulogdValue(f[1]), qulogdValue(f[2])

	a := r.lr.Attributes()
	keepOriginal(a, r.body)
	putNonEmpty(a, "user.name", user)
	putNonEmpty(a, "client.address", ip)
	putNonEmpty(a, "vstan.qnap.computer_name", computer)
	if isEvent {
		app, content := qulogdValue(f[3]), f[5]
		putNonEmpty(a, "vstan.qnap.application", app)
		putNonEmpty(a, "vstan.qnap.category", qulogdValue(f[4]))
		content = strings.TrimPrefix(content, "["+f[3]+"] ")
		if disk, state, ok := qulogdDisk(content); ok {
			a.PutStr("vstan.qnap.disk", disk)
			a.PutStr("vstan.qnap.state", state)
		}
		r.lr.Body().SetStr(content)
		return nil
	}
	conn, res, action := qulogdValue(f[3]), qulogdValue(f[4]), qulogdValue(f[5])
	putNonEmpty(a, "vstan.qnap.connection_type", conn)
	putNonEmpty(a, "vstan.qnap.resource", res)
	putNonEmpty(a, "event.action", action)
	switch action {
	case "Login Success":
		a.PutStr("event.outcome", "success")
	case "Login Fail":
		a.PutStr("event.outcome", "failure")
	}
	r.lr.Body().SetStr(qulogdConnBody(user, action, ip, conn, res))
	return nil
}

// qulogdConnBody is "<user> <Action> from <ip> via <type> (<resource>)" with each empty part left out.
func qulogdConnBody(user, action, ip, conn, res string) string {
	var parts []string
	for _, p := range []string{user, action} {
		if p != "" {
			parts = append(parts, p)
		}
	}
	if ip != "" {
		parts = append(parts, "from "+ip)
	}
	if conn != "" {
		parts = append(parts, "via "+conn)
	}
	if res != "" {
		parts = append(parts, "("+res+")")
	}
	return strings.Join(parts, " ")
}

// qulogdDisk reads a quoted disk label and the trailing state of a connect or disconnect text. The label
// runs from the first to the last double quote and keeps any quote inside it.
func qulogdDisk(text string) (disk, state string, ok bool) {
	first, last := strings.Index(text, `"`), strings.LastIndex(text, `"`)
	if first < 0 || last <= first+1 {
		return "", "", false
	}
	switch text[last+1:] {
	case qulogdConnected:
		state = "Connected"
	case qulogdGone:
		state = "Disconnected"
	default:
		return "", "", false
	}
	return text[first+1 : last], state, true
}
