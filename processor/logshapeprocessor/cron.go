// Copyright 2026 V-Lad
// SPDX-License-Identifier: Apache-2.0

package logshapeprocessor

import (
	"regexp"
	"strings"

	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
)

var cronShape = regexp.MustCompile(`^cron: (.*)$`)

// cronBranch takes the tag of a "cron: ..." body as the service and strips it: journald names the
// logger program in the resource, which is wrong for these lines. A journald record of the identifier
// CRON with no tag gets the service and keeps its text.
type cronBranch struct{}

func newCronBranch() *cronBranch { return &cronBranch{} }

var cronMailText = regexp.MustCompile(`MAIL \(mailed .* bytes of output but got status`)

// cronMailNoise reports the two lines cron writes when it cannot mail a job's output: the text
// "MAIL (mailed ... bytes of output but got status ..." anywhere in the line, and a lone ")".
func cronMailNoise(text string) bool {
	return text == ")" || cronMailText.MatchString(text)
}

// cronService reports whether the record's service.name, on the resource or else on the record, is
// "/usr/sbin/cron" or ends in "cron" (case-sensitive).
func cronService(res pcommon.Resource, lr plog.LogRecord) bool {
	v, ok := res.Attributes().Get(serviceKey)
	if !ok {
		v, ok = lr.Attributes().Get(serviceKey)
	}
	return ok && strings.HasSuffix(v.AsString(), "cron")
}

func (*cronBranch) name() string { return "cron" }

func (*cronBranch) claims(r *rec) bool {
	if strings.HasPrefix(r.body, "cron: ") && cronShape.MatchString(r.body) {
		return true
	}
	return r.body != "" && journalIdent(r.lr) == "CRON"
}

func (*cronBranch) parse(r *rec) error {
	text := r.body
	if m := cronShape.FindStringSubmatch(r.body); m != nil {
		text = m[1]
	}
	keepOriginal(r.lr.Attributes(), r.body)
	r.res.Attributes().PutStr("service.name", "cron")
	r.lr.Body().SetStr(text)
	return nil
}
