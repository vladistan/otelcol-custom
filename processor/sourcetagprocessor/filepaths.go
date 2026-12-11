// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package sourcetagprocessor

import (
	"path"
	"regexp"

	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
)

const (
	filePathAttr = "log.file.path"
	fileNameAttr = "log.file.name"
	logTypeAttr  = "log_type"
	sourceFile   = "file"
)

// logTypeRe finds the first of these words in a file name, in either case; the match keeps its case.
var logTypeRe = regexp.MustCompile(`(?i)(access|error|debug|info)`)

// filePathRules tags records read from files.
type filePathRules struct {
	rows     []FilePath
	fallback bool
}

func newFilePathRules(rows []FilePath, fallback bool) *filePathRules {
	if len(rows) == 0 {
		return nil
	}
	return &filePathRules{rows: rows, fallback: fallback}
}

// apply sets log.source and log_type on a record that carries a file name or path, unless the record
// already holds a value for them. Without the fallback, a record whose path matches no row is left alone.
func (f *filePathRules) apply(lr plog.LogRecord) {
	if f == nil {
		return
	}
	attrs := lr.Attributes()
	file := strAttr(attrs, fileNameAttr)
	filePath := strAttr(attrs, filePathAttr)
	if file == "" && filePath == "" {
		return
	}
	if !f.fallback && !f.listed(filePath) {
		return
	}
	if file == "" {
		file = path.Base(filePath)
	}
	source := sourceFile
	if s := f.sourceFor(filePath); s != "" {
		source = s
	}
	putIfAbsent(lr, sourceAttr, source)
	if m := logTypeRe.FindString(file); m != "" {
		putIfAbsent(lr, logTypeAttr, m)
	}
}

// listed reports whether the path holds the substring of any row.
func (f *filePathRules) listed(filePath string) bool {
	for _, row := range f.rows {
		if contains(filePath, row.Contains) {
			return true
		}
	}
	return false
}

// sourceFor returns the log.source of the last row that sets one and whose substring the path contains.
func (f *filePathRules) sourceFor(filePath string) string {
	source := ""
	for _, row := range f.rows {
		if row.LogSource != "" && contains(filePath, row.Contains) {
			source = row.LogSource
		}
	}
	return source
}

// serviceFor returns the service of the last row that sets one and whose substring the record's path contains.
func (f *filePathRules) serviceFor(lr plog.LogRecord) (string, bool) {
	filePath := strAttr(lr.Attributes(), filePathAttr)
	if filePath == "" {
		return "", false
	}
	name, found := "", false
	for _, row := range f.rows {
		if row.ServiceName != "" && contains(filePath, row.Contains) {
			name, found = row.ServiceName, true
		}
	}
	return name, found
}

// splitServices sets the resource service.name of each resource from its records' paths. Records that
// resolve to different services move into their own resource, as the filelog receiver groups them.
func (f *filePathRules) splitServices(ld plog.Logs) {
	if f == nil {
		return
	}
	n := ld.ResourceLogs().Len()
	for i := 0; i < n; i++ {
		f.splitResource(ld, ld.ResourceLogs().At(i))
	}
}

func (f *filePathRules) splitResource(ld plog.Logs, rl plog.ResourceLogs) {
	type key struct {
		name  string
		found bool
	}
	var order []key
	seen := map[key]bool{}
	for j := 0; j < rl.ScopeLogs().Len(); j++ {
		records := rl.ScopeLogs().At(j).LogRecords()
		for k := 0; k < records.Len(); k++ {
			name, found := f.serviceFor(records.At(k))
			if k := (key{name, found}); !seen[k] {
				seen[k] = true
				order = append(order, k)
			}
		}
	}
	if len(order) == 0 {
		return
	}
	// The first group stays in place; each other group moves to a copy of the resource.
	for _, group := range order[1:] {
		dst := ld.ResourceLogs().AppendEmpty()
		rl.Resource().CopyTo(dst.Resource())
		dst.SetSchemaUrl(rl.SchemaUrl())
		for j := 0; j < rl.ScopeLogs().Len(); j++ {
			src := rl.ScopeLogs().At(j)
			sd := dst.ScopeLogs().AppendEmpty()
			src.Scope().CopyTo(sd.Scope())
			sd.SetSchemaUrl(src.SchemaUrl())
			src.LogRecords().RemoveIf(func(lr plog.LogRecord) bool {
				name, found := f.serviceFor(lr)
				if (key{name, found}) != group {
					return false
				}
				lr.CopyTo(sd.LogRecords().AppendEmpty())
				return true
			})
		}
		setService(dst.Resource().Attributes(), group.name, group.found)
	}
	setService(rl.Resource().Attributes(), order[0].name, order[0].found)
}

func setService(res pcommon.Map, name string, found bool) {
	if found {
		res.PutStr(serviceName, name)
	}
}

func strAttr(m pcommon.Map, key string) string {
	if v, ok := m.Get(key); ok && v.Type() == pcommon.ValueTypeStr {
		return v.Str()
	}
	return ""
}

func putIfAbsent(lr plog.LogRecord, key, value string) {
	if !hasValue(lr.Attributes(), key) {
		lr.Attributes().PutStr(key, value)
	}
}
