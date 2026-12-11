// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package heartbeatreceiver

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDocs_MacEdgeNoteListsTheGaugeWithUnitAndAttribute(t *testing.T) {
	raw, err := os.ReadFile("../../docs/macos-edge.md")
	require.NoError(t, err)
	row := "| `" + metricName + "` | `" + metricUnit + "` | `" + attrStartTime + "` |"
	assert.True(t, strings.Contains(string(raw), row), "docs/macos-edge.md lacks the row %s", row)
}
