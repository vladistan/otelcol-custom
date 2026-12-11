// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package logshapeprocessor

import (
	"strings"

	"go.opentelemetry.io/collector/pdata/plog"
)

const (
	fullMessageKey  = "full_message"
	tracebackMarker = "Traceback (most recent call last):"
)

// putTraceback copies the Python traceback of the full_message attribute to exception.stacktrace,
// from the first marker on. full_message stays as it is and a record without the marker is not touched.
func putTraceback(lr plog.LogRecord) {
	v, ok := lr.Attributes().Get(fullMessageKey)
	if !ok {
		return
	}
	text := v.AsString()
	if i := strings.Index(text, tracebackMarker); i >= 0 {
		lr.Attributes().PutStr(stacktraceKey, text[i:])
	}
}
