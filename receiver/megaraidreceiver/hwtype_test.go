// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package megaraidreceiver

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vladistan/otelcol-custom/receiver/hwschema"
)

// The series signature of the lab host: hw.temperature has no hw.type, hw.status has one for each component.
func TestSeriesSignature_TemperatureHasNoHwTypeAndStatusKeepsIt(t *testing.T) {
	s, _, _ := newTestScraper(t, testConfig(), labFake(t))

	md := s.scrape(context.Background()).metrics

	temps := points(md, metricTemperature)
	require.NotEmpty(t, temps)
	for _, p := range temps {
		_, has := p.attrs[hwschema.AttrType]
		assert.False(t, has, "a temperature point carries no hw.type: %v", p.attrs)
		assert.NotEmpty(t, p.attrs[hwschema.AttrID], "but it keeps its identity")
		assert.NotEmpty(t, p.attrs[attrLocation], "and its sensor location")
	}
	types := map[string]bool{}
	for _, p := range points(md, metricStatus) {
		types[p.attrs[hwschema.AttrType]] = true
	}
	for _, want := range []string{typeController, typeLogicalDisk, typePhysicalDisk, typeBattery} {
		assert.True(t, types[want], "hw.status keeps hw.type %s", want)
	}
}

func TestSeriesSignature_EveryTemperatureSourceCarriesNoHwType(t *testing.T) {
	dev, m := loadBundle(t, filepath.Join("testdata", "c2208-a-host0"))
	s, _, _ := newTestScraper(t, testConfig(), dev, controller{HostNo: m.HostNo, PCI: m.PCI})

	md := s.scrape(context.Background()).metrics

	seen := map[string]bool{}
	for _, p := range points(md, metricTemperature) {
		seen[p.attrs[attrLocation]] = true
		_, has := p.attrs[hwschema.AttrType]
		assert.False(t, has, "location %s", p.attrs[attrLocation])
	}
	assert.NotEmpty(t, seen, "the fixture has temperatures")
}
