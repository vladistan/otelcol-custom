// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package tightvncprocessor

import (
	"testing"
)

// Every value is invented. The shapes are those the server writes for each key a viewer presses.
var keyboardMessages = []string{
	"Prepare to inject the key event:vkCode = 1, release = 0, extended = 0",
	"The modifier states before:ctrl = 0; m_menuIsPressed = 0; m_deleteIsPressed = 0; m_shiftIsPressed = 0; m_winIsPressed = 0;",
	"The modifier states after:ctrl = 0; m_menuIsPressed = 0; m_deleteIsPressed = 0; m_shiftIsPressed = 1; m_winIsPressed = 0;",
	"set keyboard event (keySym = 1, down = 1)",
	"Received the 1 keysym, down = 1",
	"Received the 0x1 keysym, down = 0",
	"Current keyboard layout = 1",
	"Variable states before generate key events to get the char:x = 1; resistantToCaps = 0; shiftPressNeeded = 0;",
}

func TestKeyboardLines_AreDroppedWithTheDefaultList(t *testing.T) {
	for _, msg := range keyboardMessages {
		for _, rest := range []string{" " + msg, " : " + msg, " - " + msg, " + " + msg} {
			if got := run(t, utcConfig(), stamped(rest)); len(got) != 0 {
				t.Errorf("kept %q", rest)
			}
		}
	}
}

func TestKeyboardLines_AreDroppedWhenDropPrefixesIsReplaced(t *testing.T) {
	for _, list := range [][]string{{"Control client"}, {}, nil} {
		cfg := utcConfig()
		cfg.DropPrefixes = list
		for _, msg := range keyboardMessages {
			if got := run(t, cfg, stamped(" "+msg)); len(got) != 0 {
				t.Errorf("drop_prefixes %q kept %q", list, msg)
			}
		}
	}
}

func TestKeyboardLines_AnErrorWordInTheValuesDoesNotKeepThem(t *testing.T) {
	msg := "Variable states before generate key events to get the char:error = 1; failed = 0;"

	if got := run(t, utcConfig(), stamped(" "+msg)); len(got) != 0 {
		t.Errorf("kept %q", msg)
	}
}

func TestKeyboardLines_OtherLinesOfTheSameStartAreKept(t *testing.T) {
	for _, msg := range []string{
		"Received the file list request",
		"Received the keysym",
		"Received the update request for 1 keysym",
		"Current keyboard",
		"set keyboard layout",
	} {
		if got := run(t, utcConfig(), stamped(" "+msg)); len(got) != 1 {
			t.Errorf("dropped %q", msg)
		}
	}
}

func TestKeyboardLines_AnErrorMarkedLineIsKept(t *testing.T) {
	got := runOne(t, stamped(" ! Current keyboard layout cannot be read"))

	if v := got.Body().Str(); v != "Current keyboard layout cannot be read" {
		t.Errorf("body = %q", v)
	}
}

// A line outside the format is passed on raw, so the shapes are matched on the raw text too.
func TestKeyboardLines_AreDroppedWhenTheLineIsOutsideTheFormat(t *testing.T) {
	raw := []string{
		"[ 4100/14320] 2026-01-15 Prepare to inject the key event:vkCode = 1, release = 0, extended = 0",
		"[ 4100/14320 The modifier states after:ctrl = 0; m_shiftIsPressed = 1;",
		"set keyboard event (keySym = 1, down = 1)",
		"  Received the 1 keysym, down = 1",
		"06:720 : Current keyboard layout = 1",
	}
	raw = append(raw, keyboardMessages...)
	for _, body := range raw {
		if got := run(t, utcConfig(), body); len(got) != 0 {
			t.Errorf("kept %q", body)
		}
	}
}

// The pieces a wrapped keyboard line leaves on a line of its own.
func TestKeyboardLines_ContinuationLinesAreDropped(t *testing.T) {
	for _, body := range []string{
		" m_menuIsPressed = 0; m_deleteIsPressed = 0; m_shiftIsPressed = 0; m_winIsPressed = 0;",
		"resistantToCaps = 0; invariantToShift = 0; shiftedKey = 0;",
		" shiftPressNeeded = 0; shiftUpNeeded = 0; ctrlPressNeeded = 0; altPressNeeded = 0;",
		"release = 0, extended = 0",
		"keySym = 1, down = 1)",
		", down = 1",
	} {
		if got := run(t, utcConfig(), body); len(got) != 0 {
			t.Errorf("kept %q", body)
		}
		if got := run(t, utcConfig(), stamped(" "+body)); len(got) != 0 {
			t.Errorf("kept the stamped %q", body)
		}
	}
}

func TestKeyboardLines_AreDroppedFromAJoinedRecord(t *testing.T) {
	body := stamped(" Some other line") + "\n" + stamped(" Current keyboard layout = 1")

	if got := run(t, utcConfig(), body); len(got) != 0 {
		t.Errorf("kept a record that holds a keyboard line")
	}
}

func TestKeyboardLines_OtherLinesOutsideTheFormatAreKept(t *testing.T) {
	for _, body := range []string{"service stopped", "down = the server is down", "Received the file list request"} {
		if got := run(t, utcConfig(), body); len(got) != 1 {
			t.Errorf("dropped %q", body)
		}
	}
}
