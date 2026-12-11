// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package smartreceiver

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vladistan/otelcol-custom/receiver/smartdecode/smarttest"
)

// The golden series signature says where hw.type is: on hw.status only, never on hw.temperature.
func TestSeriesSignature_TemperatureHasNoHwTypeAndStatusKeepsIt(t *testing.T) {
	bus := newBus()
	bus.addATA("sda", smarttest.HealthyATA("SN1"))
	bus.addNVMe("nvme0", smarttest.HealthyNVMe("NV1"))

	var temperature, status int
	for _, line := range seriesSignature(newHarness(t, bus).scrape()) {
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
