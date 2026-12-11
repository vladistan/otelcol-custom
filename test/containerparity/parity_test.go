// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// Package containerparity compares the edge container parsers (regex parse, severity map, and the OTTL
// statement that builds the HTTP body) with the logshape branches that replace them.
package containerparity

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"go.opentelemetry.io/collector/pdata/plog"

	"github.com/vladistan/otelcol-custom/processor/logshapeprocessor"
	"github.com/vladistan/otelcol-custom/test/ottlparity"
)

// parser mirrors one edge container parser: an optional match filter, an optional ANSI strip, a regex
// whose named groups become attributes, and the group that becomes the body.
type parser struct {
	match    *regexp.Regexp
	re       *regexp.Regexp
	ansi     bool
	bodyFrom string
	http     bool
}

var ansiCodes = regexp.MustCompile("\x1b\\[[0-9;]*m")

var parsers = map[string]parser{
	"postgres": {
		re:       regexp.MustCompile(`^(?P<log_timestamp>[\d\-]+\s[\d:\.]+)\s+(?P<timezone>\w+)\s+\[(?P<pid>\d+)\]\s+(?P<log_level>\w+):\s*(?P<log_message>.*)`),
		bodyFrom: "log_message",
	},
	"gocd": {
		re:       regexp.MustCompile(`^jvm\s+\d+\s+\|\s+(?P<log_timestamp>[\d\-]+\s[\d:,]+)\s+(?P<log_level>\w+)\s+\[(?P<component>[^\]]+)\]\s+(?P<class>[\w\.]+):(?P<line>\d+)\s+-\s+(?P<log_message>.*)`),
		bodyFrom: "log_message",
	},
	"litellm_http": {
		match: regexp.MustCompile(`^(INFO|DEBUG|WARNING|ERROR|CRITICAL):\s+\d`),
		re:    regexp.MustCompile(`^(?P<log_level>\w+):\s+(?P<client_address>[\d\.]+):(?P<client_port>\d+)\s+-\s+"(?P<http_request_method>\w+)\s+(?P<url_path>\S+)\s+HTTP/[\d\.]+"?\s+(?P<http_response_status_code>\d+)`),
		http:  true,
	},
	"litellm_app": {
		match:    regexp.MustCompile(`- LiteLLM:`),
		ansi:     true,
		re:       regexp.MustCompile(`^\d{2}:\d{2}:\d{2}\s+-\s+(?P<component>\w+):(?P<log_level>\w+):\s+(?P<source_file>[^:]+):(?P<source_line>\d+)\s+-\s+(?P<log_message>.*)`),
		bodyFrom: "log_message",
	},
}

var severityMap = map[string]plog.SeverityNumber{
	"debug": plog.SeverityNumberDebug, "info": plog.SeverityNumberInfo, "statement": plog.SeverityNumberInfo,
	"log": plog.SeverityNumberInfo, "notice": plog.SeverityNumberInfo, "warn": plog.SeverityNumberWarn,
	"warning": plog.SeverityNumberWarn, "error": plog.SeverityNumberError, "fatal": plog.SeverityNumberFatal,
}

// httpRenames are the underscore groups copied to dotted names, then removed.
var httpRenames = [][2]string{
	{"http_request_method", "http.request.method"}, {"url_path", "url.path"},
	{"http_response_status_code", "http.response.status_code"}, {"client_address", "client.address"},
	{"client_port", "client.port"},
}

func (p parser) apply(lr plog.LogRecord) {
	text := lr.Body().Str()
	if p.match != nil && !p.match.MatchString(text) {
		return
	}
	a := lr.Attributes()
	a.PutStr("original_message", text)
	if p.ansi {
		text = ansiCodes.ReplaceAllString(text, "")
	}
	m := p.re.FindStringSubmatch(text)
	if m == nil {
		return
	}
	for i, n := range p.re.SubexpNames() {
		if n != "" {
			a.PutStr(n, m[i])
		}
	}
	if p.bodyFrom != "" {
		v, _ := a.Get(p.bodyFrom)
		lr.Body().SetStr(v.Str())
		a.Remove(p.bodyFrom)
	}
	if p.http {
		for _, r := range httpRenames {
			if v, ok := a.Get(r[0]); ok {
				a.PutStr(r[1], v.Str())
				a.Remove(r[0])
			}
		}
	}
	if v, ok := a.Get("log_level"); ok {
		if n, ok := severityMap[strings.ToLower(v.Str())]; ok {
			lr.SetSeverityNumber(n)
			lr.SetSeverityText(v.Str())
		}
	}
}

// containerLogsStatement reads the HTTP body statement from the edge OTTL notes in dir.
func containerLogsStatement(t *testing.T, dir string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "ottl-group-a.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(data), "\n") {
		if s, ok := strings.CutPrefix(line, "1 set(body, Concat("); ok {
			return "set(body, Concat(" + s
		}
	}
	t.Fatal("the HTTP body statement is not in ottl-group-a.md")
	return ""
}

// oldPipeline runs the container parser, then the OTTL statement, as the edge does.
func oldPipeline(t *testing.T, name, statement string) ottlparity.LogsProcessor {
	t.Helper()
	ottl, err := ottlparity.OTTLTransformLogs(statement)
	if err != nil {
		t.Fatalf("ottl: %v", err)
	}
	return afterParser(name, ottl)
}

// afterParser runs the container parser name on the records and then next.
func afterParser(name string, next ottlparity.LogsProcessor) ottlparity.LogsProcessor {
	p := parsers[name]
	return func(ctx context.Context, in plog.Logs) (plog.Logs, error) {
		for _, lr := range in.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().All() {
			p.apply(lr)
		}
		return next(ctx, in)
	}
}

func input(line string) plog.Logs {
	ld := plog.NewLogs()
	rl := ld.ResourceLogs().AppendEmpty()
	rl.Resource().Attributes().PutStr("service.name", "litellm")
	lr := rl.ScopeLogs().AppendEmpty().LogRecords().AppendEmpty()
	lr.Body().SetStr(line)
	return ld
}

const rec = "resource[0].scope[0].record[0]."

// keys turns attribute and field names into the difference keys of the first record.
func keys(prefix string, names ...string) []string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = rec + prefix + n
	}
	return out
}

func attrs(names ...string) []string { return keys("attr.", names...) }

// A fixture group is a set of lines of one format that must show the same differences. The parser
// keeps its fields under their group names and the branch writes OpenTelemetry names, so those
// renames are approved. Anything else that differs fails the test.
type group struct {
	name     string
	format   string
	lines    []string
	approved []string
}

var postgresRenames = append(attrs("log.record.original", "log_level", "log_timestamp", "original_message", "pid", "process.pid", "timezone"),
	rec+"severity")

var gocdRenames = attrs("class", "code.function.name", "code.line.number", "component", "line", "log.record.original",
	"log_level", "log_timestamp", "original_message", "thread.name")

var httpAttrRenames = attrs("client.port", "http.response.status_code", "log.record.original", "log_level", "network.protocol.name",
	"network.protocol.version", "original_message", "vstan.uvicorn.status_text")

var appRenames = attrs("code.file.path", "code.line.number", "component", "log.record.original", "log_level",
	"original_message", "source_file", "source_line")

var groups = []group{
	{"postgres levels", "postgres", []string{
		`2026-11-19 19:47:24.232 UTC [708688] ERROR:  duplicate key value violates unique constraint "example_key"`,
		`2026-11-19 22:42:20.918 UTC [815116] LOG:  deleted 0 row(s)`,
		`2026-11-19 15:50:21.286 UTC [779331] FATAL:  permission denied for database "appdb"`,
		`2026-11-13 22:35:25.159 UTC [12188] WARNING:  could not open statistics file`,
		`2026-11-13 22:35:25.159 UTC [12188] NOTICE:  relation "t" already exists, skipping`,
	}, postgresRenames},
	// The standalone continuation lines: the branch also writes the kind attribute, and the parser's severity
	// word STATEMENT is INFO in the branch.
	{"postgres standalone statement", "postgres", []string{
		`2026-01-01 00:00:00.000 UTC [123] STATEMENT:  select 1`,
	}, append(append([]string(nil), postgresRenames...), attrs("vstan.postgres.statement")...)},
	{"postgres standalone detail", "postgres", []string{
		`2026-01-01 00:00:00.000 UTC [123] DETAIL:  Key (id)=(1) already exists.`,
	}, append(append([]string(nil), postgresRenames...), attrs("vstan.postgres.detail")...)},
	{"postgres standalone hint", "postgres", []string{
		`2026-01-01 00:00:00.000 UTC [123] HINT:  Check the table.`,
	}, append(append([]string(nil), postgresRenames...), attrs("vstan.postgres.hint")...)},
	{"postgres standalone context", "postgres", []string{
		`2026-01-01 00:00:00.000 UTC [123] CONTEXT:  while updating tuple`,
	}, append(append([]string(nil), postgresRenames...), attrs("vstan.postgres.context")...)},
	{"gocd levels", "gocd", []string{
		`jvm 1    | 2026-11-19 22:00:01,123 INFO  [qtp1-5] ConfigRepository:123 - Loaded 3 pipelines`,
		`jvm 1    | 2026-11-19 22:00:02,000 WARN  [qtp1-6] MaterialUpdate:7 - Slow poll`,
	}, gocdRenames},
	// The parser class pattern has no $, so it leaves an inner class line unparsed; the branch reads it.
	{"gocd inner class", "gocd", []string{
		`jvm 1    | 2026-11-19 22:00:03,500 ERROR [qtp1-7] a.b.Worker$Inner:88 - Job failed`,
	}, append(attrs("code.function.name", "code.line.number", "log.record.original", "original_message", "thread.name"),
		rec+"body", rec+"severity", rec+"severity_number")},
	{"litellm access lines", "litellm_http", []string{
		`INFO:     203.0.113.9:4000 - "POST /chat/completions HTTP/1.1" 200 OK`,
		`INFO:     203.0.113.9:4001 - "GET /health/liveliness HTTP/1.1" 200 OK`,
	}, httpAttrRenames},
	// The branch lifts a 4xx status to WARN; the parser keeps the INFO of the prefix.
	{"litellm access line with a client error", "litellm_http", []string{
		`INFO:     203.0.113.10:5000 - "GET /models HTTP/1.1" 404 Not Found`,
	}, append(append([]string(nil), httpAttrRenames...), rec+"severity", rec+"severity_number")},
	{"litellm proxy lines", "litellm_app", []string{
		"\x1b[92m23:18:55 - LiteLLM:ERROR\x1b[0m: langsmith.py:392 - Error sending batch",
		"\x1b[92m23:18:56 - LiteLLM:INFO\x1b[0m: utils.py:77 - Wrapper completed",
	}, appRenames},
	{"litellm proxy warning", "litellm_app", []string{
		"\x1b[92m23:18:57 - LiteLLM:WARNING\x1b[0m: utils.py:78 - Slow upstream",
	}, append(append([]string(nil), appRenames...), rec+"severity")},
	// The parser filter wants "- LiteLLM:", so a "LiteLLM Proxy" line is not parsed at all.
	{"litellm proxy lines with a component name of two words", "litellm_app", []string{
		"\x1b[92m07:13:58 - LiteLLM Proxy:INFO\x1b[0m: policy_registry.py:577 - Synced 0 policies",
	}, append(attrs("code.file.path", "code.line.number", "log.record.original"),
		rec+"body", rec+"severity", rec+"severity_number")},
}

func TestParity_ContainerParsers(t *testing.T) {
	dir := os.Getenv("OTEL_PARITY_CORPUS_DIR")
	if dir == "" {
		t.Skip("OTEL_PARITY_CORPUS_DIR is not set")
	}
	stmt := containerLogsStatement(t, dir)
	f := logshapeprocessor.NewFactory()
	newP := ottlparity.ComponentLogs(f, f.CreateDefaultConfig())
	for _, g := range groups {
		t.Run(g.name, func(t *testing.T) {
			oldP := oldPipeline(t, g.format, stmt)
			var diffs []ottlparity.Difference
			for _, line := range g.lines {
				d, err := ottlparity.Compare(context.Background(), oldP, newP, input(line))
				if err != nil {
					t.Fatal(err)
				}
				diffs = append(diffs, d...)
			}
			ottlparity.Check(t, diffs, g.approved)
		})
	}
}

// The access line body must be the same: METHOD path status. A query string is the one place it can
// differ, because the parser keeps the query in the path and the branch splits it off.
func TestParity_AccessLineBodyWithAQuery(t *testing.T) {
	dir := os.Getenv("OTEL_PARITY_CORPUS_DIR")
	if dir == "" {
		t.Skip("OTEL_PARITY_CORPUS_DIR is not set")
	}
	f := logshapeprocessor.NewFactory()
	newP := ottlparity.ComponentLogs(f, f.CreateDefaultConfig())
	oldP := oldPipeline(t, "litellm_http", containerLogsStatement(t, dir))
	line := `INFO:     203.0.113.9:4000 - "GET /v1/models?limit=5 HTTP/1.1" 200 OK`
	diffs, err := ottlparity.Compare(context.Background(), oldP, newP, input(line))
	if err != nil {
		t.Fatal(err)
	}
	ottlparity.Check(t, diffs, append(append([]string(nil), httpAttrRenames...), rec+"body", rec+"attr.url.path", rec+"attr.url.query"))
}
