// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package windiskhealthreceiver

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vladistan/otelcol-custom/receiver/smartdecode"
	"github.com/vladistan/otelcol-custom/receiver/smartdecode/smarttest"
)

// hw.type is on hw.status only, never on hw.temperature, as in the smart receiver.
func TestSeriesSignature_TemperatureHasNoHwTypeAndStatusKeepsIt(t *testing.T) {
	b := newFakeBus()
	ata := sataDisk(smarttest.HealthyATA("SN1"))
	ata.tempErr, ata.predErr = smartdecode.ErrUnsupported, smartdecode.ErrUnsupported
	nvme := nvmeDisk(smarttest.HealthyNVMe("NV1"))
	nvme.tempErr, nvme.predErr = smartdecode.ErrUnsupported, smartdecode.ErrUnsupported
	b.add("PhysicalDrive0", ata)
	b.add("PhysicalDrive1", nvme)

	var temperature, status int
	for _, line := range seriesSignature(newHarness(t, b).scrape()) {
		name, _, _ := strings.Cut(line, "|")
		hasType := false
		for _, key := range strings.Split(line[strings.LastIndex(line, "|")+1:], ",") {
			hasType = hasType || key == "hw.type"
		}
		switch name {
		case "hw.temperature":
			temperature++
			assert.False(t, hasType, line)
		case "hw.status":
			status++
			assert.True(t, hasType, line)
		}
	}
	require.NotZero(t, temperature)
	require.NotZero(t, status)
}
