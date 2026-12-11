// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package winlogprocessor

import (
	"strings"
	"unicode/utf8"

	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
)

const (
	contextInfoField     = "ContextInfo"
	contextPrefix        = "winlog.context."
	scriptBlockTextKey   = eventDataPrefix + "ScriptBlockText"
	scriptBlockTruncated = scriptBlockTextKey + ".truncated"
)

// bodyContextKeys are the context keys appended to the short body, in order.
var bodyContextKeys = []string{"severity", "user", "command_name", "script_name"}

type contextKV struct{ key, value string }

// parseContextInfo reads the `Key = value` lines of a PowerShell ContextInfo
// block. Lines without " = " are skipped; keys are lower-cased with
// underscores for spaces; empty values are dropped.
func parseContextInfo(text string) []contextKV {
	var pairs []contextKV
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		line = strings.TrimLeft(line, " \t")
		key, value, ok := strings.Cut(line, " = ")
		if !ok {
			// "Command Name = " loses its trailing blank: the value is empty.
			if key, ok = strings.CutSuffix(line, " ="); !ok {
				continue
			}
			value = ""
		}
		key = strings.ReplaceAll(strings.ToLower(strings.TrimSpace(key)), " ", "_")
		value = strings.TrimSpace(value)
		if key != "" && value != "" {
			pairs = append(pairs, contextKV{key, value})
		}
	}
	return pairs
}

// shapeContext sets winlog.context.* from ContextInfo, shortens the body unless
// a summary already replaced it, and drops the XML copy.
func shapeContext(record plog.LogRecord, message string, data []dataField) {
	var raw string
	for _, field := range data {
		if field.key == contextInfoField {
			raw = field.value
		}
	}
	pairs := parseContextInfo(raw)
	if len(pairs) == 0 {
		return
	}
	attrs := record.Attributes()
	values := make(map[string]string, len(pairs))
	for _, kv := range pairs {
		attrs.PutStr(contextPrefix+kv.key, kv.value)
		values[kv.key] = kv.value
	}
	if record.Body().Str() == message {
		record.Body().SetStr(contextBody(message, values))
	}
	attrs.Remove(originalMessageKey)
	attrs.Remove(originalMessageTruncatedKey)
}

// contextBody is the first non-empty message line plus key=value pairs.
func contextBody(message string, values map[string]string) string {
	var sb strings.Builder
	for _, line := range strings.Split(message, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			sb.WriteString(line)
			break
		}
	}
	for _, key := range bodyContextKeys {
		if v := values[key]; v != "" {
			sb.WriteString(" " + key + "=" + v)
		}
	}
	return sb.String()
}

// capScriptBlock cuts winlog.event_data.ScriptBlockText at the byte cap.
func (p *winlogProcessor) capScriptBlock(attrs pcommon.Map) {
	value, ok := attrs.Get(scriptBlockTextKey)
	if !ok || value.Type() != pcommon.ValueTypeStr {
		return
	}
	if cut, truncated := cutAtBoundary(value.Str(), p.maxOriginalBytes); truncated {
		value.SetStr(cut)
		attrs.PutBool(scriptBlockTruncated, true)
	}
}

// cutAtBoundary cuts text to at most limit bytes on a character boundary;
// limit 0 means no cap.
func cutAtBoundary(text string, limit int) (string, bool) {
	if limit <= 0 || len(text) <= limit {
		return text, false
	}
	for limit > 0 && !utf8.RuneStart(text[limit]) {
		limit--
	}
	return text[:limit], true
}
