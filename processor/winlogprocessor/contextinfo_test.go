// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package winlogprocessor

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
)

const testHostApplication = `C:\WINDOWS\System32\WindowsPowerShell\v1.0\powershell.exe -InputFormat None -Noninteractive -NoProfile -ExecutionPolicy unrestricted -f C:\ProgramData\Amazon\SSM\InstanceData\mi-EXAMPLE\document\orchestration\00000000-0000-0000-0000-000000000000\awsrunPowerShellScript\0.awsrunPowerShellScript\_script.ps1`

func contextInfoBlock(lines ...string) string {
	return "        " + strings.Join(lines, "\r\n        ") + "\r\n"
}

func powerShellContextEvent(contextInfo string) receiverEvent {
	return receiverEvent{
		channel:  "Microsoft-Windows-PowerShell/Operational",
		provider: "Microsoft-Windows-PowerShell",
		id:       4100,
		recordID: 9001,
		level:    "Warning",
		message:  "Error Message = System error.\r\n\r\nFully Qualified Error ID = RuntimeException\r\n\r\nContext:\r\n" + contextInfo,
		eventData: map[string]any{
			"ContextInfo": contextInfo,
			"UserData":    "",
			"Payload":     "CommandInvocation(Out-Default)",
		},
		xml: "<Event><System><Level>3</Level><Keywords>0x0</Keywords></System></Event>",
	}
}

func fullContextInfo() string {
	return contextInfoBlock(
		"Severity = Warning",
		"Host Name = ConsoleHost",
		"Host Version = 5.1.20348.2849",
		"Host ID = 11111111-2222-3333-4444-555555555555",
		"Host Application = "+testHostApplication,
		"Engine Version = 5.1.20348.2849",
		"Runspace ID = 66666666-7777-8888-9999-000000000000",
		"Pipeline ID = 1",
		"Command Name = ",
		"Command Type = Script",
		"Script Name = ",
		"Command Path = ",
		"Sequence Number = 15",
		`User = WORKGROUP\SYSTEM`,
		"Connected User = ",
		"Shell ID = Microsoft.PowerShell",
	)
}

func TestContextInfoSetsAttributesAndShortBody(t *testing.T) {
	event := powerShellContextEvent(fullContextInfo())
	record := shapeCfg(t, &Config{}, event)
	want := map[string]string{
		"winlog.context.severity":         "Warning",
		"winlog.context.host_name":        "ConsoleHost",
		"winlog.context.host_version":     "5.1.20348.2849",
		"winlog.context.host_id":          "11111111-2222-3333-4444-555555555555",
		"winlog.context.host_application": testHostApplication,
		"winlog.context.engine_version":   "5.1.20348.2849",
		"winlog.context.runspace_id":      "66666666-7777-8888-9999-000000000000",
		"winlog.context.pipeline_id":      "1",
		"winlog.context.command_type":     "Script",
		"winlog.context.sequence_number":  "15",
		"winlog.context.user":             `WORKGROUP\SYSTEM`,
		"winlog.context.shell_id":         "Microsoft.PowerShell",
	}
	for key, value := range want {
		if got := attrString(t, record, key); got != value {
			t.Errorf("%s = %q, want %q", key, got, value)
		}
	}
	for _, key := range []string{"command_name", "script_name", "command_path", "connected_user"} {
		if _, ok := record.Attributes().Get(contextPrefix + key); ok {
			t.Errorf("%s%s is set for an empty value", contextPrefix, key)
		}
	}
	wantBody := `Error Message = System error. severity=Warning user=WORKGROUP\SYSTEM`
	if got := record.Body().Str(); got != wantBody {
		t.Errorf("body = %q, want %q", got, wantBody)
	}
	if len(record.Body().Str()) >= len(event.message) {
		t.Errorf("body is not shorter than the message")
	}
	for _, key := range []string{originalMessageKey, originalMessageTruncatedKey} {
		if _, ok := record.Attributes().Get(key); ok {
			t.Errorf("%s is kept after ContextInfo parsed", key)
		}
	}
	if got := attrString(t, record, "winlog.event_data.ContextInfo"); got != event.eventData["ContextInfo"] {
		t.Errorf("ContextInfo event data changed")
	}
}

func TestContextInfoPartialAndMalformedLines(t *testing.T) {
	cases := []struct {
		name     string
		info     string
		set      map[string]string
		unset    []string
		wantBody string
	}{
		{
			name:     "missing keys",
			info:     contextInfoBlock("Severity = Error", "Host Name = ConsoleHost"),
			set:      map[string]string{"severity": "Error", "host_name": "ConsoleHost"},
			unset:    []string{"user", "host_application", "command_name"},
			wantBody: "Error Message = System error. severity=Error",
		},
		{
			name:     "line without separator is skipped",
			info:     contextInfoBlock("Severity = Warning", "garbage line", "Command Name = Get-Item", "User = a = b"),
			set:      map[string]string{"severity": "Warning", "command_name": "Get-Item", "user": "a = b"},
			unset:    []string{"garbage_line"},
			wantBody: "Error Message = System error. severity=Warning user=a = b command_name=Get-Item",
		},
		{
			name:     "lf separated",
			info:     "Severity = Warning\nScript Name = C:\\x.ps1\n",
			set:      map[string]string{"severity": "Warning", "script_name": `C:\x.ps1`},
			wantBody: `Error Message = System error. severity=Warning script_name=C:\x.ps1`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			record := shapeCfg(t, &Config{}, powerShellContextEvent(tc.info))
			for key, value := range tc.set {
				if got := attrString(t, record, contextPrefix+key); got != value {
					t.Errorf("%s = %q, want %q", key, got, value)
				}
			}
			for _, key := range tc.unset {
				if _, ok := record.Attributes().Get(contextPrefix + key); ok {
					t.Errorf("%s%s is set, want unset", contextPrefix, key)
				}
			}
			if got := record.Body().Str(); got != tc.wantBody {
				t.Errorf("body = %q, want %q", got, tc.wantBody)
			}
		})
	}
}

func TestContextInfoWithoutParsedKeysKeepsRecord(t *testing.T) {
	event := powerShellContextEvent("nothing parseable\r\n")
	record := shapeCfg(t, &Config{}, event)
	if got := record.Body().Str(); got != event.message {
		t.Errorf("body = %q, want the message", got)
	}
	if _, ok := record.Attributes().Get(originalMessageKey); !ok {
		t.Error("original_message is dropped without parsed ContextInfo")
	}
}

func TestEventWithoutContextInfoIsUnchanged(t *testing.T) {
	event := receiverEvent{
		channel:   "Security",
		provider:  "Microsoft-Windows-Security-Auditing",
		id:        4624,
		recordID:  77,
		level:     "Information",
		message:   "An account was successfully logged on.\r\n\r\nSubject:\r\n\tSecurity ID:\t\tS-1-5-18",
		eventData: map[string]any{"SubjectUserSid": "S-1-5-18", "LogonType": "3"},
		xml:       "<Event><System><Level>4</Level><Keywords>0x8020000000000000</Keywords></System></Event>",
	}
	record := shapeCfg(t, &Config{}, event)
	if got := record.Body().Str(); got != event.message {
		t.Errorf("body = %q, want the message", got)
	}
	if got := attrString(t, record, originalMessageKey); got != event.xml {
		t.Errorf("original_message = %q, want the XML", got)
	}
	record.Attributes().Range(func(key string, _ pcommon.Value) bool {
		if strings.HasPrefix(key, contextPrefix) {
			t.Errorf("unexpected attribute %s", key)
		}
		return true
	})
}

func scriptEvent(text string) receiverEvent {
	event := realPowerShell4104()
	event.eventData["ScriptBlockText"] = text
	return event
}

func TestScriptBlockTextIsCutAtTheByteCap(t *testing.T) {
	multi := strings.Repeat("é", 20) // 2 bytes each
	cases := []struct {
		name      string
		text      string
		max       int
		want      string
		truncated bool
	}{
		{"cut on a rune boundary", multi, 7, strings.Repeat("é", 3), true},
		{"cut at an even size", multi, 8, strings.Repeat("é", 4), true},
		{"short text is untouched", "Get-Item", 100, "Get-Item", false},
		{"exact size is untouched", "Get-Item", 8, "Get-Item", false},
		{"zero cap is no cap", multi, 0, multi, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			record := shapeCfg(t, &Config{OriginalMessageMaxBytes: tc.max}, scriptEvent(tc.text))
			got := attrString(t, record, scriptBlockTextKey)
			if got != tc.want || !utf8.ValidString(got) {
				t.Errorf("ScriptBlockText = %q, want %q", got, tc.want)
			}
			v, ok := record.Attributes().Get(scriptBlockTruncated)
			if ok != tc.truncated || (ok && !v.Bool()) {
				t.Errorf("truncated attribute present = %v, want %v", ok, tc.truncated)
			}
		})
	}
}

type corpusRow struct {
	Body          string         `json:"body"`
	LogAttributes map[string]any `json:"log_attributes"`
}

func (r corpusRow) event() receiverEvent {
	str := func(key string) string { s, _ := r.LogAttributes[key].(string); return s }
	id, _ := r.LogAttributes["winlog.event_id"].(float64)
	data := map[string]any{}
	for key, value := range r.LogAttributes {
		if name, ok := strings.CutPrefix(key, eventDataPrefix); ok {
			data[name] = value
		}
	}
	var keywords []any
	if list, ok := r.LogAttributes["winlog.keywords"].([]any); ok {
		keywords = list
	}
	return receiverEvent{
		channel:   strings.TrimPrefix(str("log.source"), "winlog:"),
		provider:  str("winlog.provider_name"),
		id:        int64(id),
		message:   r.Body,
		keywords:  keywords,
		eventData: data,
		xml:       str(originalMessageKey),
	}
}

func TestCorpusRowsKeepShapeExceptContextInfo(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("no home directory")
	}
	file, err := os.Open(filepath.Join(home, ".local", "state", "otel-parity", "corpus-winlog.jsonl"))
	if err != nil {
		t.Skip("corpus not present")
	}
	t.Cleanup(func() { _ = file.Close() })
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 0, 1<<20), 16<<20)
	var rows []corpusRow
	for scanner.Scan() {
		var row corpusRow
		if err := json.Unmarshal(scanner.Bytes(), &row); err != nil {
			t.Fatalf("corpus line: %v", err)
		}
		rows = append(rows, row)
	}
	logs := plog.NewLogs()
	h := newHarnessCfg(t, &Config{})
	for _, row := range rows {
		row.event().toLogRecord().CopyTo(logs.ResourceLogs().AppendEmpty().ScopeLogs().AppendEmpty().LogRecords().AppendEmpty())
	}
	if err := h.proc.ConsumeLogs(context.Background(), logs); err != nil {
		t.Fatalf("consume: %v", err)
	}
	if got := h.sink.LogRecordCount(); got != len(rows) {
		t.Fatalf("forwarded %d records, want %d", got, len(rows))
	}
	covered := 0
	index := 0
	for _, batch := range h.sink.AllLogs() {
		for r := 0; r < batch.ResourceLogs().Len(); r++ {
			scopes := batch.ResourceLogs().At(r).ScopeLogs()
			for s := 0; s < scopes.Len(); s++ {
				records := scopes.At(s).LogRecords()
				for i := 0; i < records.Len(); i++ {
					record, row := records.At(i), rows[index]
					index++
					if !strings.Contains(row.Body, "Host Application =") {
						if got := record.Body().Str(); got != row.Body {
							t.Errorf("row %d body = %q, want %q", index-1, got, row.Body)
						}
						continue
					}
					covered++
					if _, ok := record.Attributes().Get(originalMessageKey); ok {
						t.Errorf("row %d keeps original_message", index-1)
					}
					if _, ok := record.Attributes().Get("winlog.context.host_application"); !ok {
						t.Errorf("row %d has no winlog.context.host_application", index-1)
					}
					if len(record.Body().Str()) >= len(row.Body) {
						t.Errorf("row %d body is not shorter", index-1)
					}
				}
			}
		}
	}
	t.Logf("covered %d ContextInfo rows of %d", covered, len(rows))
}
