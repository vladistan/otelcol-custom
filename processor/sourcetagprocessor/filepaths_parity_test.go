// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package sourcetagprocessor

import (
	"regexp"
	"strings"
	"testing"
)

// edgeResult is what the filelog operators leave on one record.
type edgeResult struct {
	source, logType, service string
	hasLogType, hasService   bool
}

var edgeLogType = regexp.MustCompile(`(?i)(access|error|debug|info)`)

// edgeRows are the filelog operators that add resource service.name, in operator order.
var edgeRows = []struct{ contains, service string }{
	{"ExampleDB", "database"},
	{"/app/logs/", "database"},
	{"/pipeline/", "pipeline"},
	{"/var/log/hv", "hypervisor"},
}

// edgeReference applies the operators in order: add log.source, regex_parser on the file name, then one
// add per row whose substring the path contains.
func edgeReference(r record) edgeResult {
	res := edgeResult{source: "file"}
	if m := edgeLogType.FindString(r.name); r.name != "" && m != "" {
		res.logType, res.hasLogType = m, true
	}
	if r.path != "" {
		for _, row := range edgeRows {
			if strings.Contains(r.path, row.contains) {
				res.service, res.hasService = row.service, true
			}
		}
	}
	return res
}

func TestFilePaths_ParityWithEdgeOperators(t *testing.T) {
	cfg := &Config{FilePaths: []FilePath{
		{Contains: "ExampleDB", ServiceName: "database"},
		{Contains: "/app/logs/", ServiceName: "database"},
		{Contains: "/pipeline/", ServiceName: "pipeline"},
		{Contains: "/var/log/hv", ServiceName: "hypervisor"},
	}}
	inputs := []record{
		{"ErrorLog.txt", "/srv/ExampleDB/Logs/ErrorLog.txt"},
		{"AccessLog.txt", "/srv/ExampleDB/Logs/AccessLog.txt"},
		{"8000_RequestLog.txt", "/srv/ExampleDB/Logs/8000_RequestLog.txt"},
		{"out.log", "/srv/app/logs/out.log"},
		{"pipeline-plain.log", "/srv/pipeline/logs/pipeline-plain.log"},
		{"active", "/var/log/hv/tasks/active"},
		{"index", "/var/log/hv/tasks/index"},
		{"debug-2024.log", "/srv/pipeline/debug-2024.log"},
		{"info_error.log", "/srv/other/info_error.log"},
		{"ERROR.LOG", "/srv/ExampleDB/pipeline/ERROR.LOG"},
		{"syslog", "/var/log/syslog"},
		{"x.log", ""},
	}
	for _, in := range inputs {
		t.Run(in.path+"|"+in.name, func(t *testing.T) {
			want := edgeReference(in)

			lr, svc, hasSvc := runOne(t, cfg, in)

			src, _ := attrStr(lr, "log.source")
			lt, hasLT := attrStr(lr, "log_type")
			got := edgeResult{src, lt, svc, hasLT, hasSvc}
			if got != want {
				t.Errorf("processor %+v, edge reference %+v", got, want)
			}
		})
	}
}
