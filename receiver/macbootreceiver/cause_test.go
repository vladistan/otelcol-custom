// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package macbootreceiver

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestParseShutdownCause(t *testing.T) {
	for name, tc := range map[string]struct {
		in    string
		cause int
		ok    bool
	}{
		"positive": {"2024-01-02 03:04:05.000 Df kernel[0:1] (AppleSMC) Previous shutdown cause: 5\n", 5, true},
		"negative": {"Timestamp Ty Process[PID:TID]\n2024-01-02 kernel: Previous shutdown cause: -128\n", -128, true},
		"zero":     {"Previous shutdown cause: 0", 0, true},
		"last":     {"Previous shutdown cause: 3\nPrevious shutdown cause: 7\n", 7, true},
		"no match": {"Filtering the log data using \"eventMessage CONTAINS x\"\nNo entries\n", 0, false},
		"empty":    {"", 0, false},
	} {
		t.Run(name, func(t *testing.T) {
			cause, ok := parseShutdownCause(tc.in)
			assert.Equal(t, tc.ok, ok)
			assert.Equal(t, tc.cause, cause)
		})
	}
}
