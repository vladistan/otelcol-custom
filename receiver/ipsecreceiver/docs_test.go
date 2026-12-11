// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package ipsecreceiver

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/pdata/pmetric"
)

// readmeMetrics reads the "Metrics" table of the README as name to "kind unit".
func readmeMetrics(t *testing.T) map[string]string {
	t.Helper()
	raw, err := os.ReadFile("README.md")
	require.NoError(t, err)
	_, section, found := strings.Cut(string(raw), "\n## Metrics\n")
	require.True(t, found, "README.md has no Metrics section")
	section, _, _ = strings.Cut(section, "\n## ")
	out := map[string]string{}
	for _, line := range strings.Split(section, "\n") {
		cells := strings.Split(line, "|")
		if len(cells) < 5 || !strings.HasPrefix(strings.TrimSpace(cells[1]), "`ipsec.") {
			continue
		}
		kind, _, _ := strings.Cut(strings.TrimSpace(cells[2]), ",")
		out[strings.Trim(strings.TrimSpace(cells[1]), "`")] = kind + " " + strings.TrimSpace(cells[3])
	}
	return out
}

func TestDocs_ReadmeMetricTableMatchesTheEmittedMetrics(t *testing.T) {
	r, _ := newTestReceiver(t, cfgFor(fakeVici(t, [][]byte{eventAlpha()}, nil), false), nil)
	md := r.scrape(context.Background(), time.Unix(2000, 0))

	emitted := map[string]string{}
	ms := md.ResourceMetrics().At(0).ScopeMetrics().At(0).Metrics()
	for i := range ms.Len() {
		m := ms.At(i)
		kind := "gauge"
		if m.Type() == pmetric.MetricTypeSum {
			kind = "sum"
		}
		emitted[m.Name()] = kind + " " + m.Unit()
	}

	assert.Equal(t, emitted, readmeMetrics(t))
}
