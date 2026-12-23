// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// cspell:ignore qulogd qlogd qulogd2 qnap

package logshapeprocessor

import (
	"testing"

	"go.opentelemetry.io/collector/pdata/plog"
)

// The branch claims by the service name, so the sample file of this branch is a keyed one.
func init() { attributeKeyed["qulogd"] = true }

// INVENTED rows: the layout is "Label: value" fields joined by ", ", with the free text last. Names and
// addresses are documentation values.
func qEvent(user, ip, computer, app, category, content string) string {
	return "event log: Users: " + user + ", Source IP: " + ip + ", Computer name: " + computer +
		", Application: " + app + ", Category: " + category + ", Content: " + content
}

func qConn(user, ip, computer, conn, res, action string) string {
	return "conn log: Users: " + user + ", Source IP: " + ip + ", Computer name: " + computer +
		", Connection type: " + conn + ", Accessed resources: " + res + ", Action: " + action
}

func qInput(body string, sev plog.SeverityNumber, text string) input {
	return input{body: body, resource: map[string]any{"service.name": "qulogd"}, severity: sev, severityText: text}
}

func qOnly(t *testing.T) *harness {
	t.Helper()
	cfg := defaultConfig()
	cfg.Branches = []string{"qulogd"}
	return newHarness(t, cfg)
}

func qAttr(t *testing.T, lr plog.LogRecord, key, want string) {
	t.Helper()
	v, ok := lr.Attributes().Get(key)
	if !ok || v.Str() != want {
		t.Errorf("%s = %q (set %v), want %q", key, v.Str(), ok, want)
	}
}

func qNoAttr(t *testing.T, lr plog.LogRecord, keys ...string) {
	t.Helper()
	for _, k := range keys {
		if v, ok := lr.Attributes().Get(k); ok {
			t.Errorf("%s = %q, want unset", k, v.Str())
		}
	}
}

func qNoFailure(t *testing.T, h *harness) {
	t.Helper()
	if got := h.counter(parseFailedMetric, "format"); len(got) != 0 {
		t.Errorf("parse_failed = %v, want none", got)
	}
}

func TestQulogd_ClaimsEventAndConnRows(t *testing.T) {
	for name, body := range map[string]string{
		"event": qEvent("admin", "192.0.2.10", "nas-one", "Firmware Update", "System", "[Firmware Update] Updated to 5.1.2"),
		"conn":  qConn("admin", "192.0.2.10", "---", "HTTP", "Administration", "Login Success"),
	} {
		t.Run(name, func(t *testing.T) {
			h := qOnly(t)

			lr, _ := h.run(qInput(body, plog.SeverityNumberInfo, "INFO"))

			qAttr(t, lr, "user.name", "admin")
			qAttr(t, lr, "client.address", "192.0.2.10")
			qNoFailure(t, h)
		})
	}
}

func TestQulogd_OtherPrefixOrServicePassesUnchanged(t *testing.T) {
	for name, in := range map[string]input{
		"other prefix":  {body: "audit log: Users: admin, Source IP: 192.0.2.10", resource: map[string]any{"service.name": "qulogd"}},
		"other service": {body: qConn("admin", "192.0.2.10", "---", "HTTP", "Administration", "Login Fail"), resource: map[string]any{"service.name": "sshd"}},
		"no service":    {body: qConn("admin", "192.0.2.10", "---", "HTTP", "Administration", "Login Fail")},
	} {
		t.Run(name, func(t *testing.T) {
			h := qOnly(t)

			lr, _ := h.run(in)

			w4Untouched(t, lr, in.body, map[string]any{})
			qNoFailure(t, h)
		})
	}
}

func TestQulogd_DashesSetNoAttribute(t *testing.T) {
	h := qOnly(t)
	body := qEvent("---", "---", "---", "Malware Remover", "---", "[Malware Remover] Scan finished")

	lr, _ := h.run(qInput(body, plog.SeverityNumberInfo, "INFO"))

	qNoAttr(t, lr, "user.name", "client.address", "vstan.qnap.computer_name", "vstan.qnap.category")
	qAttr(t, lr, "vstan.qnap.application", "Malware Remover")
	w4Body(t, lr, "Scan finished")
}

func TestQulogd_EventRows_GiveBodyWithoutPrefixAndTheAttributes(t *testing.T) {
	for _, tt := range []struct {
		name, user, ip, computer, app, category, content, body string
	}{
		{"snapshot", "admin", "192.0.2.10", "nas-one", "Storage & Snapshots", "Snapshot", "[Storage & Snapshots] Snapshot taken of volume DataVol1.", "Snapshot taken of volume DataVol1."},
		{"raid", "System", "---", "---", "Storage & Snapshots", "RAID", "[Storage & Snapshots] RAID group 1 is rebuilding.", "RAID group 1 is rebuilding."},
		{"firmware", "admin", "198.51.100.7", "nas-one", "Firmware Update", "System", "[Firmware Update] Firmware updated.", "Firmware updated."},
		{"app center", "System", "127.0.0.1", "localhost", "App Center", "Application", "[App Center] Installed app Example.", "Installed app Example."},
		{"malware", "System", "---", "---", "Malware Remover", "Scan", "[Malware Remover] Scan found no threats.", "Scan found no threats."},
		{"io ports", "System", "---", "---", "Hardware Status", "I/O Ports", "[Hardware Status] Port 2 link is up.", "Port 2 link is up."},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := qOnly(t)
			in := qEvent(tt.user, tt.ip, tt.computer, tt.app, tt.category, tt.content)

			lr, _ := h.run(qInput(in, plog.SeverityNumberWarn, "WARN"))

			w4Body(t, lr, tt.body)
			w4Severity(t, lr, plog.SeverityNumberWarn, "WARN")
			qAttr(t, lr, "vstan.qnap.application", tt.app)
			qAttr(t, lr, "vstan.qnap.category", tt.category)
			qAttr(t, lr, "user.name", tt.user)
			if tt.ip == "---" {
				qNoAttr(t, lr, "client.address")
			} else {
				qAttr(t, lr, "client.address", tt.ip)
			}
			if tt.computer == "---" {
				qNoAttr(t, lr, "vstan.qnap.computer_name")
			} else {
				qAttr(t, lr, "vstan.qnap.computer_name", tt.computer)
			}
			qAttr(t, lr, originalKey, in)
			qNoFailure(t, h)
		})
	}
}

func TestQulogd_ContentWithoutOrWithAnotherPrefix_StaysWhole(t *testing.T) {
	for name, content := range map[string]string{
		"no prefix":      "Volume DataVol1 is full.",
		"another prefix": "[Qsync] Volume DataVol1 is full.",
	} {
		t.Run(name, func(t *testing.T) {
			h := qOnly(t)

			lr, _ := h.run(qInput(qEvent("admin", "---", "---", "Storage & Snapshots", "Volume", content), plog.SeverityNumberInfo, "INFO"))

			w4Body(t, lr, content)
			qAttr(t, lr, "vstan.qnap.category", "Volume")
		})
	}
}

func TestQulogd_ConnRows_GiveTheBodyAndTheOutcome(t *testing.T) {
	for _, tt := range []struct {
		name, user, ip, conn, res, action, body, outcome string
	}{
		{"http fail", "alice", "192.0.2.39", "HTTP", "Administration", "Login Fail", "alice Login Fail from 192.0.2.39 via HTTP (Administration)", "failure"},
		{"http success", "alice", "192.0.2.39", "HTTP", "Administration", "Login Success", "alice Login Success from 192.0.2.39 via HTTP (Administration)", "success"},
		{"ssh fail", "bob", "203.0.113.5", "SSH", "---", "Login Fail", "bob Login Fail from 203.0.113.5 via SSH", "failure"},
		{"sftp fail", "bob", "203.0.113.5", "SFTP", "---", "Login Fail", "bob Login Fail from 203.0.113.5 via SFTP", "failure"},
		{"other action", "alice", "192.0.2.39", "HTTP", "Administration", "Logout", "alice Logout from 192.0.2.39 via HTTP (Administration)", ""},
		{"no user", "---", "192.0.2.39", "HTTP", "Administration", "Login Fail", "Login Fail from 192.0.2.39 via HTTP (Administration)", "failure"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := qOnly(t)

			lr, _ := h.run(qInput(qConn(tt.user, tt.ip, "---", tt.conn, tt.res, tt.action), plog.SeverityNumberWarn, "WARN"))

			w4Body(t, lr, tt.body)
			w4Severity(t, lr, plog.SeverityNumberWarn, "WARN")
			qAttr(t, lr, "event.action", tt.action)
			qAttr(t, lr, "vstan.qnap.connection_type", tt.conn)
			if tt.outcome == "" {
				qNoAttr(t, lr, "event.outcome")
			} else {
				qAttr(t, lr, "event.outcome", tt.outcome)
			}
			if tt.res == "---" {
				qNoAttr(t, lr, "vstan.qnap.resource")
			} else {
				qAttr(t, lr, "vstan.qnap.resource", tt.res)
			}
			if tt.user == "---" {
				qNoAttr(t, lr, "user.name")
			}
			qNoFailure(t, h)
		})
	}
}

func driveRow(content string) string {
	return qEvent("System", "---", "---", "Hardware Status", "Drives", content)
}

func TestQulogd_DriveRows_GiveTheDiskAndItsState(t *testing.T) {
	for _, tt := range []struct{ state, sev string }{{"Connected", "INFO"}, {"Disconnected", "ERROR"}} {
		t.Run(tt.state, func(t *testing.T) {
			h := qOnly(t)
			text := `"Host: 3.5" SATA HDD 1": ` + tt.state + "."

			lr, _ := h.run(qInput(driveRow("[Hardware Status] "+text), plog.SeverityNumberInfo, tt.sev))

			w4Body(t, lr, text)
			qAttr(t, lr, "vstan.qnap.disk", `Host: 3.5" SATA HDD 1`)
			qAttr(t, lr, "vstan.qnap.state", tt.state)
		})
	}
}

func TestQulogd_OtherDriveTexts_KeepTheFullBodyAndSetNoDisk(t *testing.T) {
	for name, text := range map[string]string{
		"medium error":  `Medium error detected on "Host: 3.5" SATA HDD 1".`,
		"io error":      "Read  I/O error, sense data 3/11/00, on disk 2.",
		"other ending":  `"Host: 3.5" SATA HDD 1": Ejected.`,
		"no quote":      "Disk 1: Connected.",
		"bare medium":   "Medium error",
		"open quote":    `"Host: 3.5 SATA HDD 1: Disconnected.`,
		"only one mark": `Disk "x: Disconnected.`,
	} {
		t.Run(name, func(t *testing.T) {
			h := qOnly(t)

			lr, _ := h.run(qInput(driveRow("[Hardware Status] "+text), plog.SeverityNumberWarn, "WARN"))

			w4Body(t, lr, text)
			qNoAttr(t, lr, "vstan.qnap.disk", "vstan.qnap.state")
			qNoFailure(t, h)
		})
	}
}

func TestQulogd_ALabelMissingOrMovedLeavesTheRowAndCountsAFailure(t *testing.T) {
	for name, body := range map[string]string{
		"event without category":  "event log: Users: admin, Source IP: 192.0.2.10, Computer name: nas-one, Application: App Center, Content: [App Center] x",
		"event labels swapped":    "event log: Source IP: 192.0.2.10, Users: admin, Computer name: nas-one, Application: App Center, Category: Application, Content: [App Center] x",
		"conn without action":     "conn log: Users: admin, Source IP: 192.0.2.10, Computer name: ---, Connection type: HTTP, Accessed resources: Administration",
		"conn changed order":      "conn log: Users: admin, Source IP: 192.0.2.10, Computer name: ---, Action: Login Fail, Connection type: HTTP, Accessed resources: Administration",
		"qsync style row":         "event log: Users: admin, Source IP: 192.0.2.10, Computer name: nas-one, Application: Qsync, Folder: Team, Content: [Qsync] Folder shared.",
		"file station style conn": "conn log: Users: admin, Source IP: 192.0.2.10, Computer name: ---, Connection type: File Station, Action: Download",
	} {
		t.Run(name, func(t *testing.T) {
			h := qOnly(t)

			lr, _ := h.run(qInput(body, plog.SeverityNumberWarn, "WARN"))

			if lr.Body().Str() != body || lr.Attributes().Len() != 0 {
				t.Errorf("record changed: body %q attrs %v", lr.Body().Str(), lr.Attributes().AsRaw())
			}
			w4Severity(t, lr, plog.SeverityNumberWarn, "WARN")
			w4Failed(t, h, "qulogd")
		})
	}
}

func TestQulogd_AQsyncRowWithTheEventLabelsIsShaped(t *testing.T) {
	h := qOnly(t)

	lr, _ := h.run(qInput(qEvent("admin", "192.0.2.10", "nas-one", "Qsync", "Folder", "[Qsync] Folder shared."), plog.SeverityNumberInfo, "INFO"))

	w4Body(t, lr, "Folder shared.")
	qAttr(t, lr, "vstan.qnap.application", "Qsync")
}

func TestQulogd_DisabledBranchClaimsNothing(t *testing.T) {
	cfg := defaultConfig()
	cfg.Branches = []string{"smartd"}
	h := newHarness(t, cfg)
	body := qConn("admin", "192.0.2.10", "---", "HTTP", "Administration", "Login Fail")

	lr, _ := h.run(qInput(body, plog.SeverityNumberWarn, "WARN"))

	if lr.Body().Str() != body {
		t.Errorf("body = %q", lr.Body().Str())
	}
}

// The rows as the daemon sends them (a dash for the empty fields), and the syslog attributes the record
// carries next to the severity. The Users label is also accepted without its colon.
func qRealAttrs() map[string]any {
	return map[string]any{
		"log.source":     "syslog",
		"net.host.name":  "nas-one",
		"net.host.ip":    "192.0.2.50",
		"priority":       int64(30),
		"process.pid":    int64(1234),
		"source.address": "192.0.2.50",
	}
}

func TestQulogd_UsersLabelWithOrWithoutColon_BothParse(t *testing.T) {
	scan := "[Malware Remover] Scan completed."
	disk := `[Hardware Status] "Host: 3.5" SATA HDD 1": Disconnected.`
	for _, tt := range []struct {
		name, body, wantBody string
		sev                  plog.SeverityNumber
		sevText              string
		disk                 bool
		app, category        string
	}{
		{"real info row", "event log: Users: alice, Source IP: ---, Computer name: ---, Application: Malware Remover, Category: General, Content: " + scan,
			"Scan completed.", plog.SeverityNumberInfo, "INFO", false, "Malware Remover", "General"},
		{"info row without the colon", "event log: Users alice, Source IP: ---, Computer name: ---, Application: Malware Remover, Category: General, Content: " + scan,
			"Scan completed.", plog.SeverityNumberInfo, "INFO", false, "Malware Remover", "General"},
		{"real error row with the disk", "event log: Users: alice, Source IP: ---, Computer name: ---, Application: Hardware Status, Category: Drives, Content: " + disk,
			`"Host: 3.5" SATA HDD 1": Disconnected.`, plog.SeverityNumberError, "ERROR", true, "Hardware Status", "Drives"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := qOnly(t)
			in := qInput(tt.body, tt.sev, tt.sevText)
			in.attrs = qRealAttrs()
			if tt.sev == plog.SeverityNumberError {
				in.attrs["priority"] = int64(27)
			}

			lr, _ := h.run(in)

			w4Body(t, lr, tt.wantBody)
			w4Severity(t, lr, tt.sev, tt.sevText)
			qAttr(t, lr, "user.name", "alice")
			qAttr(t, lr, "vstan.qnap.application", tt.app)
			qAttr(t, lr, "vstan.qnap.category", tt.category)
			qNoAttr(t, lr, "client.address", "vstan.qnap.computer_name")
			qAttr(t, lr, originalKey, tt.body)
			qAttr(t, lr, "net.host.name", "nas-one")
			if tt.disk {
				qAttr(t, lr, "vstan.qnap.disk", `Host: 3.5" SATA HDD 1`)
				qAttr(t, lr, "vstan.qnap.state", "Disconnected")
			} else {
				qNoAttr(t, lr, "vstan.qnap.disk", "vstan.qnap.state")
			}
			qNoFailure(t, h)
		})
	}
}

func TestQulogd_QlogdService_ShapesLikeQulogd(t *testing.T) {
	h := qOnly(t)
	body := qEvent("alice", "192.0.2.10", "nas-example", "Malware Remover", "General", "[Malware Remover] Started scanning.")
	in := input{body: body, resource: map[string]any{"service.name": "qlogd"}, severity: plog.SeverityNumberInfo, severityText: "INFO"}

	lr, _ := h.run(in)

	w4Body(t, lr, "Started scanning.")
	w4Severity(t, lr, plog.SeverityNumberInfo, "INFO")
	qAttr(t, lr, "user.name", "alice")
	qAttr(t, lr, "client.address", "192.0.2.10")
	qAttr(t, lr, "vstan.qnap.computer_name", "nas-example")
	qNoFailure(t, h)
}

func TestQulogd_QlogdServiceOnTheRecord_ShapesToo(t *testing.T) {
	h := qOnly(t)
	body := qEvent("alice", "---", "---", "Malware Remover", "General", "[Malware Remover] Started scanning.")
	in := input{body: body, attrs: map[string]any{"service.name": "qlogd"}}

	lr, _ := h.run(in)

	w4Body(t, lr, "Started scanning.")
	qNoFailure(t, h)
}

func TestQulogd_SimilarServiceNamesPassUnchanged(t *testing.T) {
	for _, svc := range []string{"qlog", "qulogd2", "sshd"} {
		t.Run(svc, func(t *testing.T) {
			h := qOnly(t)
			body := qEvent("alice", "192.0.2.10", "nas-example", "Malware Remover", "General", "[Malware Remover] Started scanning.")
			in := input{body: body, resource: map[string]any{"service.name": svc}}

			lr, _ := h.run(in)

			w4Untouched(t, lr, body, map[string]any{})
		})
	}
}

func TestQulogd_SecondDeviceRows_ApplicationAndCategoryMayBeEmpty(t *testing.T) {
	for _, tt := range []struct {
		name, app, category, content, body string
		sev                                plog.SeverityNumber
		sevText                            string
	}{
		{"ampersand and quotes", "Storage & Snapshots", "Volume", `[Storage & Snapshots] Started reclaiming space on volume "DataVol1". Storage pool "1".`,
			`Started reclaiming space on volume "DataVol1". Storage pool "1".`, plog.SeverityNumberInfo, "INFO"},
		{"empty application keeps the whole content", "---", "---", `[IHM] Started analyzing disk "Host: Disk 3". Analysis started by the alice.`,
			`[IHM] Started analyzing disk "Host: Disk 3". Analysis started by the alice.`, plog.SeverityNumberInfo, "INFO"},
		{"warning", "Storage & Snapshots", "Snapshot", "[Storage & Snapshots] Snapshot quota of volume DataVol1 is almost reached.",
			"Snapshot quota of volume DataVol1 is almost reached.", plog.SeverityNumberWarn, "WARN"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := qOnly(t)
			in := input{body: qEvent("alice", "192.0.2.10", "nas-example", tt.app, tt.category, tt.content),
				resource: map[string]any{"service.name": "qlogd"}, severity: tt.sev, severityText: tt.sevText}

			lr, _ := h.run(in)

			w4Body(t, lr, tt.body)
			w4Severity(t, lr, tt.sev, tt.sevText)
			qAttr(t, lr, "user.name", "alice")
			qAttr(t, lr, "client.address", "192.0.2.10")
			qNoAttr(t, lr, "vstan.qnap.disk", "vstan.qnap.state")
			if tt.app == "---" {
				qNoAttr(t, lr, "vstan.qnap.application", "vstan.qnap.category")
			} else {
				qAttr(t, lr, "vstan.qnap.application", tt.app)
				qAttr(t, lr, "vstan.qnap.category", tt.category)
			}
			qNoFailure(t, h)
		})
	}
}

// The rows carry a syslog priority next to the service name. The full pipeline must give them to the
// qulogd branch alone: the syslog branch claims every record with a priority, so it must not see them first.
func TestQulogd_FullPipelineWithPriority_ShapedByQulogdAloneAndSeverityKept(t *testing.T) {
	scan := "[Malware Remover] Scan completed."
	disk := `[Hardware Status] "Host: 3.5" SATA HDD 1": Disconnected.`
	quota := "[Storage & Snapshots] Snapshot quota of volume DataVol1 is almost reached."
	for _, tt := range []struct {
		name, service, body, wantBody string
		priority                      int64
		sev                           plog.SeverityNumber
		sevText, app                  string
	}{
		{"info row of qulogd", "qulogd", qEvent("alice", "---", "---", "Malware Remover", "General", scan),
			"Scan completed.", 30, plog.SeverityNumberInfo, "INFO", "Malware Remover"},
		{"error row of qulogd", "qulogd", qEvent("alice", "---", "---", "Hardware Status", "Drives", disk),
			`"Host: 3.5" SATA HDD 1": Disconnected.`, 27, plog.SeverityNumberError, "ERROR", "Hardware Status"},
		{"warn row of qlogd", "qlogd", qEvent("alice", "192.0.2.10", "nas-example", "Storage & Snapshots", "Snapshot", quota),
			"Snapshot quota of volume DataVol1 is almost reached.", 28, plog.SeverityNumberWarn, "WARN", "Storage & Snapshots"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t, defaultConfig())
			in := input{body: tt.body, resource: map[string]any{"service.name": tt.service}, severity: tt.sev, severityText: tt.sevText}
			in.attrs = qRealAttrs()
			in.attrs["priority"] = tt.priority

			lr, _ := h.run(in)

			w4Body(t, lr, tt.wantBody)
			w4Severity(t, lr, tt.sev, tt.sevText)
			qAttr(t, lr, "user.name", "alice")
			qAttr(t, lr, "vstan.qnap.application", tt.app)
			qAttr(t, lr, originalKey, tt.body)
			qNoAttr(t, lr, "vstan.syslog.parse_error")
			qNoFailure(t, h)
		})
	}
}
