// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package tcpstatereceiver

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// docMetrics reads the metric table under heading as name to unit.
func docMetrics(t *testing.T, file, heading string) map[string]string {
	t.Helper()
	raw, err := os.ReadFile(file)
	require.NoError(t, err)
	_, section, found := strings.Cut(string(raw), "\n"+heading)
	require.True(t, found, "%s has no heading %q", file, heading)
	section, _, _ = strings.Cut(section, "\n##")
	out := map[string]string{}
	for _, line := range strings.Split(section, "\n") {
		cells := strings.Split(line, "|")
		if len(cells) < 5 || !strings.HasPrefix(strings.TrimSpace(cells[1]), "`system.") {
			continue
		}
		out[strings.Trim(strings.TrimSpace(cells[1]), "`")] = strings.Trim(strings.TrimSpace(cells[3]), "`")
	}
	return out
}

func TestDocs_ListTheEmittedMetricNamesWithTheirUnits(t *testing.T) {
	md, _ := scrapeOnce(t, newFake(49152, 65535, socket{state: "established", port: 50000}))
	emitted := map[string]string{}
	metrics := md.ResourceMetrics().At(0).ScopeMetrics().At(0).Metrics()
	for i := range metrics.Len() {
		emitted[metrics.At(i).Name()] = metrics.At(i).Unit()
	}
	require.Len(t, emitted, 4)

	assert.Equal(t, emitted, docMetrics(t, "README.md", "## Metrics\n"), "receiver README")
	assert.Equal(t, emitted, docMetrics(t, "../../docs/otel-metrics.md", "### TCP state "), "docs/otel-metrics.md")
}
