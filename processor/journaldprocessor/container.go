// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package journaldprocessor

import (
	"strings"

	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
)

// arrayJoiner separates the elements of a string array.
const arrayJoiner = "\n"

// containerAccept lists the container fields that map only when their value qualifies. An empty
// value never maps, so an empty CONTAINER_NAME leaves service.name to the unit. A CONTAINER_TAG
// is an image name only when it is not Docker's default tag, the short container id.
func containerAccept() map[fieldMap]func(pcommon.Map, pcommon.Value) bool {
	nonEmpty := func(_ pcommon.Map, v pcommon.Value) bool { return v.AsString() != "" }
	return map[fieldMap]func(pcommon.Map, pcommon.Value) bool{
		{"CONTAINER_ID", "container.id"}:       nonEmpty,
		{"CONTAINER_ID_FULL", "container.id"}:  nonEmpty,
		{"CONTAINER_NAME", "container.name"}:   nonEmpty,
		{"CONTAINER_NAME", "service.name"}:     nonEmpty,
		{"IMAGE_NAME", "container.image.name"}: nonEmpty,
		{"CONTAINER_TAG", "container.image.name"}: func(body pcommon.Map, v pcommon.Value) bool {
			tag := v.AsString()
			return tag != "" && !isDefaultTag(body, tag)
		},
	}
}

// isDefaultTag reports whether tag is the short id Docker uses when no tag option is set.
func isDefaultTag(body pcommon.Map, tag string) bool {
	if id, ok := body.Get(fieldContainerID); ok && id.AsString() == tag {
		return true
	}
	full, ok := body.Get(fieldContainerIDFull)
	return ok && strings.HasPrefix(full.AsString(), tag)
}

// setContainerAttrs sets log.source on a map record and, for a container record under map_extended,
// keeps the cgroup path in systemd.cgroup because container.id then carries the container id.
func (p *journaldProcessor) setContainerAttrs(lr plog.LogRecord, body pcommon.Map) {
	source := sourceJournald
	if hasContainerField(body) {
		source = sourceDocker
	}
	lr.Attributes().PutStr(attrLogSource, source)
	if !p.config.MapExtended {
		return
	}
	cg, hasCgroup := body.Get(fieldCgroup)
	if hasCgroup && (hasText(body, fieldContainerIDFull) || hasText(body, fieldContainerID)) {
		lr.Attributes().PutStr(attrSystemdCgroup, cg.AsString())
	}
}

// hasText reports whether the entry has the field with a non-empty value.
func hasText(body pcommon.Map, field string) bool {
	v, ok := body.Get(field)
	return ok && v.AsString() != ""
}

// hasContainerField reports whether the entry carries any CONTAINER_* field.
func hasContainerField(body pcommon.Map) bool {
	found := false
	body.Range(func(k string, _ pcommon.Value) bool {
		found = strings.HasPrefix(k, containerPrefix)
		return !found
	})
	return found
}

// joinArrays replaces an array value of MESSAGE or of a CONTAINER_* field with one string, in every
// map body of the batch. A value that is not an array stays as it is.
func joinArrays(rls plog.ResourceLogsSlice) {
	for i := 0; i < rls.Len(); i++ {
		sls := rls.At(i).ScopeLogs()
		for j := 0; j < sls.Len(); j++ {
			recs := sls.At(j).LogRecords()
			for k := 0; k < recs.Len(); k++ {
				if body := recs.At(k).Body(); body.Type() == pcommon.ValueTypeMap {
					joinBodyArrays(body.Map())
				}
			}
		}
	}
}

func joinBodyArrays(body pcommon.Map) {
	body.Range(func(k string, v pcommon.Value) bool {
		if v.Type() == pcommon.ValueTypeSlice && (k == fieldMessage || strings.HasPrefix(k, containerPrefix)) {
			v.SetStr(joinSlice(v.Slice()))
		}
		return true
	})
}

// joinSlice turns an array of byte values, as journald writes binary data, into text, with U+FFFD
// for each invalid byte. Any other array becomes its elements as text, one per line.
func joinSlice(s pcommon.Slice) string {
	if s.Len() == 0 {
		return ""
	}
	if raw, ok := asBytes(s); ok {
		return string([]rune(string(raw)))
	}
	parts := make([]string, s.Len())
	for i := range parts {
		parts[i] = s.At(i).AsString()
	}
	return strings.Join(parts, arrayJoiner)
}

// asBytes reads an array whose elements are all whole numbers from 0 to 255.
func asBytes(s pcommon.Slice) ([]byte, bool) {
	raw := make([]byte, s.Len())
	for i := range raw {
		var n int64
		switch e := s.At(i); e.Type() {
		case pcommon.ValueTypeInt:
			n = e.Int()
		case pcommon.ValueTypeDouble:
			f := e.Double()
			if f != float64(int64(f)) {
				return nil, false
			}
			n = int64(f)
		default:
			return nil, false
		}
		if n < 0 || n > 255 {
			return nil, false
		}
		raw[i] = byte(n)
	}
	return raw, true
}
