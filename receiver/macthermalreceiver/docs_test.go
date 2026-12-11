// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package macthermalreceiver

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// thermalRows returns the table row of each metric in the "Thermal" section of the macOS edge note.
func thermalRows(t *testing.T) map[string][]string {
	t.Helper()
	raw, err := os.ReadFile("../../docs/macos-edge.md")
	require.NoError(t, err)
	_, section, found := strings.Cut(string(raw), "\n## Thermal\n")
	require.True(t, found, "docs/macos-edge.md has no Thermal section")
	section, _, _ = strings.Cut(section, "\n## ")
	rows := map[string][]string{}
	for _, line := range strings.Split(section, "\n") {
		cells := strings.Split(line, "|")
		if len(cells) < 6 || !strings.HasPrefix(strings.TrimSpace(cells[1]), "`system.") {
			continue
		}
		rows[strings.Trim(strings.TrimSpace(cells[1]), "`")] = cells[2:5]
	}
	return rows
}

func TestDocs_MacEdgeNoteListsEveryThermalMetricWithItsUnit(t *testing.T) {
	values := twoFans()
	for _, keys := range [][]string{dieKeys, packageKeys, proximityKeys, powerKeys, highSideKeys} {
		values[keys[0]] = sp78(40)
	}
	md := newFixture(t, values).receiver.scrape(time.Unix(1700000000, 0))

	var emitted, documented []string
	rows := thermalRows(t)
	metrics := md.ResourceMetrics().At(0).ScopeMetrics().At(0).Metrics()
	for i := range metrics.Len() {
		m := metrics.At(i)
		emitted = append(emitted, m.Name())
		if row, ok := rows[m.Name()]; assert.True(t, ok, "no table row for %s", m.Name()) {
			assert.Equal(t, "`"+m.Unit()+"`", strings.TrimSpace(row[0]), "unit of %s", m.Name())
		}
	}
	for name := range rows {
		documented = append(documented, name)
	}
	slices.Sort(emitted)
	slices.Sort(documented)
	assert.Len(t, emitted, 5)
	assert.Equal(t, emitted, documented)
}

// keysIn returns the back-quoted words of a table cell that are SMC key names.
func keysIn(cell string) []string {
	var out []string
	for i, part := range strings.Split(cell, "`") {
		if i%2 == 1 && (len(part) == 4 || strings.HasPrefix(part, "F<n>")) {
			out = append(out, part)
		}
	}
	return out
}

func TestDocs_MacEdgeNoteListsTheFullSMCKeyList(t *testing.T) {
	rows := thermalRows(t)
	var fans []string
	for _, kind := range fanKinds {
		fans = append(fans, "F<n>"+fanKeySuffixes[kind])
	}
	for name, want := range map[string][]string{
		metricFanSpeed:       append(fans, keyFanCount),
		metricCPUTemperature: slices.Concat(dieKeys, packageKeys, proximityKeys),
		metricPackagePower:   powerKeys,
		metricCPUPower:       highSideKeys,
	} {
		row, ok := rows[name]
		require.True(t, ok, "no table row for %s", name)
		assert.Equal(t, want, keysIn(row[2]), "SMC keys of %s, in the order they are tried", name)
	}
}
