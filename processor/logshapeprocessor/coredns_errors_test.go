// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package logshapeprocessor

import (
	"testing"

	"go.opentelemetry.io/collector/pdata/plog"
)

// The line forms are those of the kube-system file logs of coredns and node-cache; the names, addresses
// and ports are replaced by documentation values.
const (
	dnsErrPTRudp  = `[ERROR] plugin/errors: 2 7.2.0.192.in-addr.arpa. PTR: read udp 192.0.2.10:44123->192.0.2.53:53: i/o timeout`
	dnsErrPTRtcp  = `[ERROR] plugin/errors: 2 7.2.0.192.in-addr.arpa. PTR: read tcp 192.0.2.10:44123->192.0.2.53:53: i/o timeout`
	dnsErrAAAAudp = `[ERROR] plugin/errors: 2 app.example.org. AAAA: read udp 192.0.2.10:55001->192.0.2.53:53: i/o timeout`
)

func dnsErrInput(body string, over map[string]any) input {
	attrs := map[string]any{
		"log.iostream":  "stdout",
		"log.file.path": "/var/log/pods/kube-system_node-local-dns-abcde_00000000-0000-0000-0000-000000000000/node-cache/0.log",
		"logtag":        "F",
	}
	for k, v := range over {
		attrs[k] = v
	}
	return input{body: body, attrs: attrs}
}

func TestCoreDNS_PluginErrorsLine_IsClaimedWithSeverityAndBodyWithoutTheBracket(t *testing.T) {
	for name, line := range map[string]string{"PTR udp": dnsErrPTRudp, "PTR tcp": dnsErrPTRtcp, "AAAA udp": dnsErrAAAAudp} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, defaultConfig())

			lr, _ := h.run(dnsErrInput(line, nil))

			w4Severity(t, lr, plog.SeverityNumberError, "ERROR")
			want := line[len("[ERROR] "):]
			if got := lr.Body().Str(); got != want {
				t.Fatalf("body = %q, want %q", got, want)
			}
			if got := attrStr(t, lr.Attributes(), "log.record.original"); got != line {
				t.Fatalf("log.record.original = %q", got)
			}
			if got := h.counter(unmatchedMetric, "source"); len(got) != 0 {
				t.Errorf("unmatched = %v", got)
			}
		})
	}
}

func TestCoreDNS_PluginErrorsLevels_GiveTheSeverityOfTheBracket(t *testing.T) {
	for _, c := range []struct {
		level string
		num   plog.SeverityNumber
		text  string
	}{
		{"ERROR", plog.SeverityNumberError, "ERROR"},
		{"WARNING", plog.SeverityNumberWarn, "WARN"},
		{"INFO", plog.SeverityNumberInfo, "INFO"},
		{"DEBUG", plog.SeverityNumberUnspecified, ""},
		{"FATAL", plog.SeverityNumberUnspecified, ""},
	} {
		t.Run(c.level, func(t *testing.T) {
			line := "[" + c.level + "] plugin/errors: 2 app.example.org. AAAA: read udp 192.0.2.10:55001->192.0.2.53:53: i/o timeout"

			lr, _ := newHarness(t, defaultConfig()).run(dnsErrInput(line, nil))

			w4Severity(t, lr, c.num, c.text)
			if lr.Body().Str() == line {
				t.Fatalf("the record was not claimed: body = %q", lr.Body().Str())
			}
		})
	}
}

func TestCoreDNS_PluginErrorsLine_LeavesClientIpAsTheSourceRowSetsIt(t *testing.T) {
	for name, clientIP := range map[string]string{
		"reversed query name": "7.2.0.192.in-addr.arpa.",
		"socket address":      "192.0.2.10:44123",
	} {
		t.Run(name, func(t *testing.T) {
			lr, _ := newHarness(t, defaultConfig()).run(dnsErrInput(dnsErrPTRudp, map[string]any{"client.ip": clientIP}))

			if got := attrStr(t, lr.Attributes(), "client.ip"); got != clientIP {
				t.Fatalf("client.ip = %q, want %q", got, clientIP)
			}
			absent(t, lr.Attributes(), "client.address", "client.port")
		})
	}
}

func TestCoreDNS_PluginErrorsLineWithNoClientIp_StillHasNone(t *testing.T) {
	lr, _ := newHarness(t, defaultConfig()).run(dnsErrInput(dnsErrPTRudp, nil))

	absent(t, lr.Attributes(), "client.ip", "client.address")
}

func TestCoreDNS_QueryLine_KeepsItsShapeAndIsClaimedOnce(t *testing.T) {
	lr, _ := newHarness(t, defaultConfig()).run(dnsErrInput(coreDNSLine, nil))

	w4Body(t, lr, "SERVFAIL A nohost. 70us")
	if got := attrStr(t, lr.Attributes(), "client.address"); got != "198.51.100.42" {
		t.Fatalf("client.address = %q", got)
	}
}

func TestCoreDNS_OtherPluginLines_StayUnclaimed(t *testing.T) {
	for _, line := range []string{
		`[INFO] plugin/reload: Running configuration SHA512 = abc`,
		`[ERROR] plugin/forward: no healthy upstream`,
		`[ERROR] plugin/errors`,
		`plugin/errors: 2 app.example.org. AAAA: read udp 192.0.2.10:55001->192.0.2.53:53: i/o timeout`,
	} {
		lr, _ := newHarness(t, defaultConfig()).run(dnsErrInput(line, nil))

		if lr.Body().Str() != line {
			t.Errorf("body changed: %q -> %q", line, lr.Body().Str())
		}
	}
}

func BenchmarkCoreDNS_PluginErrorsBurst(b *testing.B) {
	p := newHarnessB(b, defaultConfig())
	b.ReportAllocs()
	for b.Loop() {
		ld := plog.NewLogs()
		sl := ld.ResourceLogs().AppendEmpty().ScopeLogs().AppendEmpty()
		for range 1000 {
			sl.LogRecords().AppendEmpty().Body().SetStr(dnsErrPTRudp)
		}
		if err := p.ConsumeLogs(b.Context(), ld); err != nil {
			b.Fatal(err)
		}
	}
}
