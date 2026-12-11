// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package macmempressurereceiver

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDocs_MacEdgeNoteListsBothMetricsWithUnitAndSysctl(t *testing.T) {
	raw, err := os.ReadFile("../../docs/macos-edge.md")
	require.NoError(t, err)
	r, _ := newTestReceiver(t, &fakeSysctl{values: map[string]uint32{sysctlLevel: 1, sysctlPercent: 40}})
	md := r.scrape(time.Unix(1700000000, 0))

	for name, sysctl := range map[string]string{metricLevel: sysctlLevel, metricPercent: sysctlPercent} {
		m, ok := metricByName(t, md, name)
		require.True(t, ok, name)
		row := "| `" + name + "` | `" + m.Unit() + "` | `" + sysctl + "` |"
		assert.True(t, strings.Contains(string(raw), row), "docs/macos-edge.md lacks the row %s", row)
	}
}
