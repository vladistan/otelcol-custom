// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package hwschema

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// ValidUTF8 returns s with each byte that is not part of a valid UTF-8 sequence
// replaced by U+FFFD. Drive and BMC strings can hold raw bytes that Prometheus
// rejects in a label; the label is kept and the text stays readable. Valid
// text is returned as is, without a copy.
func ValidUTF8(s string) string {
	first := firstInvalid(s)
	if first < 0 {
		return s
	}
	var sb strings.Builder
	// Each invalid byte becomes three bytes, so the rest grows by at most two for every byte.
	sb.Grow(len(s) + 2*(len(s)-first))
	sb.WriteString(s[:first])
	for i := first; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			sb.WriteRune(utf8.RuneError)
		} else {
			sb.WriteString(s[i : i+size])
		}
		i += size
	}
	return sb.String()
}

// firstInvalid returns the index of the first byte that is not part of a valid
// UTF-8 sequence, or -1.
func firstInvalid(s string) int {
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			return i
		}
		i += size
	}
	return -1
}

// PrintableLabel returns s with NUL, every other control character and U+FFFD
// removed wherever they sit (invalid UTF-8 bytes become U+FFFD first, so they go
// too), then trimmed of spaces. An identify string with such bytes would
// otherwise reach a label. The result is empty when nothing printable is left.
func PrintableLabel(s string) string {
	clean := strings.Map(func(r rune) rune {
		if r == utf8.RuneError || unicode.IsControl(r) {
			return -1
		}
		return r
	}, ValidUTF8(s))
	return strings.TrimSpace(clean)
}
