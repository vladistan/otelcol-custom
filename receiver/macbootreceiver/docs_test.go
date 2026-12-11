// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package macbootreceiver

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDocs_MacEdgeNoteListsBothSignals(t *testing.T) {
	raw, err := os.ReadFile("../../docs/macos-edge.md")
	require.NoError(t, err)
	for _, row := range []string{
		"| `system.boot.time` | metric | `s` | `kern.boottime` |",
		"| `macos.boot` | log | `log.source` | `log show --last boot` |",
	} {
		assert.True(t, strings.Contains(string(raw), row), "docs/macos-edge.md lacks the row %s", row)
	}
}
