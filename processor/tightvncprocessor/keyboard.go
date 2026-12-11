// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package tightvncprocessor

import "regexp"

// keyboardLine matches the lines the server writes for each key a viewer presses. Together they
// give away what was typed, so they are dropped whatever drop_prefixes holds.
var keyboardLine = regexp.MustCompile(`^(?:Prepare to inject the key event|The modifier states (?:before|after)|` +
	`set keyboard event|Current keyboard layout|Variable states before generate key events|` +
	`Received the (?:0x[0-9a-fA-F]+|[0-9]+) keysym)`)

// keyboardRaw finds the same shapes anywhere in text that is not a parsed message, and the fields that
// a wrapped keyboard line leaves on a line of its own.
var keyboardRaw = regexp.MustCompile(`Prepare to inject the key event|The modifier states (?:before|after)|` +
	`set keyboard event|Current keyboard layout|Variable states before generate key events|` +
	`Received the (?:0x[0-9a-fA-F]+|[0-9]+) keysym|\bkeySym =|, down = [0-9]|\brelease = [0-9]+, extended =|` +
	`\bm_(?:menu|delete|shift|win)IsPressed =|\b(?:resistantToCaps|invariantToShift|shiftedKey) =|` +
	`\b(?:shiftPress|shiftUp|ctrlPress|altPress)Needed =`)

// errorMarker is the marker of a line the server writes as an error.
const errorMarker = "!"

// isKeyboardLine reports a keyboard line among parsed messages. A record that joins lines, or a line
// that is a bare piece of one, is matched anywhere in its text.
func isKeyboardLine(ln line) bool {
	if ln.marker == errorMarker {
		return false
	}
	if keyboardLine.MatchString(ln.message) {
		return true
	}
	return keyboardRaw.MatchString(ln.message)
}
