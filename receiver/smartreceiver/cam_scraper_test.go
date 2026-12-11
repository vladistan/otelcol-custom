// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package smartreceiver

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vladistan/otelcol-custom/receiver/smartdecode/smarttest"
)

// addCAM adds a SATA drive that answers through the CAM transport, with a fake pass device in between.
func addCAM(b *fakeBus, name string, drive *smarttest.ATA) *fakeCAM {
	link := &fakeCAM{drive: drive}
	b.addATA(name, &camTransport{link: link, timeout: time.Second})
	return link
}

func TestCAMScrape_ASataDriveGivesStatusAndTemperatureWithHwNamesOnly(t *testing.T) {
	bus := newBus()
	addCAM(bus, "ada0", smarttest.HealthyATA("EXAMPLE-SN-0001"))
	h := newHarness(t, bus)

	md := h.scrape()

	status := where(points(md, "hw.status"), "hw.state", "ok")
	assert.InDelta(t, 1, single(t, status, "ok state").value, 0)
	temp := single(t, points(md, "hw.temperature"), "temperature")
	assert.InDelta(t, 38, temp.value, 0)
	assert.Equal(t, "ada0", temp.attrs["hw.name"])
	assert.Equal(t, "EXAMPLE-SN-0001", temp.attrs["hw.id"])
	for _, name := range metricNames(md) {
		assert.True(t, strings.HasPrefix(name, "hw."), name)
		assert.NotContains(t, strings.ToLower(name), "smartctl", name)
	}
	assert.Empty(t, h.skipped(t))
}

func TestCAMScrape_TheSataFixtureGivesTheSameSeriesAsTheDirectFakeDrive(t *testing.T) {
	viaCAM := newBus()
	addCAM(viaCAM, "ada0", smarttest.HealthyATA("EXAMPLE-SN-0001"))
	direct := newBus()
	direct.addATA("ada0", smarttest.HealthyATA("EXAMPLE-SN-0001"))

	got := newHarness(t, viaCAM).scrape()
	want := newHarness(t, direct).scrape()

	assert.Equal(t, metricNames(want), metricNames(got))
	for _, name := range metricNames(want) {
		assert.ElementsMatch(t, points(want, name), points(got, name), name)
	}
}

func TestCAMScrape_ADriveThatDoesNotAnswerIsSkippedAndCountedAndTheOthersReport(t *testing.T) {
	bus := newBus()
	dead := addCAM(bus, "ada0", smarttest.HealthyATA("EXAMPLE-SN-0001"))
	dead.camStatus = statusCmdTimeout
	addCAM(bus, "ada1", smarttest.HealthyATA("EXAMPLE-SN-0002"))
	addCAM(bus, "ada2", smarttest.HealthyATA("EXAMPLE-SN-0003"))
	h := newHarness(t, bus)

	md := h.scrape()

	temps := points(md, "hw.temperature")
	require.Len(t, temps, 2)
	assert.ElementsMatch(t, []string{"ada1", "ada2"}, []string{temps[0].attrs["hw.name"], temps[1].attrs["hw.name"]})
	assert.Equal(t, map[string]int64{"timeout": 1}, h.skipped(t))
}

func TestCAMScrape_AStandbyDriveGetsCheckPowerModeAndNoSmartCommandAndIsCounted(t *testing.T) {
	bus := newBus()
	drive := smarttest.HealthyATA("EXAMPLE-SN-0001")
	drive.PowerMode = 0x00
	link := addCAM(bus, "ada0", drive)
	h := newHarness(t, bus)

	md := h.scrape()

	assert.Equal(t, 0, md.MetricCount())
	assert.Equal(t, []uint8{0xE5}, link.sentCommands())
	assert.Equal(t, []uint8{0xE5}, drive.Commands())
	assert.Equal(t, map[string]int64{"standby": 1}, h.skipped(t))
}

func TestCAMScrape_PowerModeAllowListDecidesWhichDrivesAreReadAndHowASkipIsCounted(t *testing.T) {
	for _, tc := range []struct {
		name      string
		powerMode uint8
		wantSkip  map[string]int64
	}{
		{name: "standby 0x00", powerMode: 0x00, wantSkip: map[string]int64{"standby": 1}},
		{name: "standby 0x01", powerMode: 0x01, wantSkip: map[string]int64{"standby": 1}},
		{name: "NV cache spun down 0x40", powerMode: 0x40, wantSkip: map[string]int64{"standby": 1}},
		{name: "unknown 0x7E", powerMode: 0x7E, wantSkip: map[string]int64{"unknown_power_mode": 1}},
		{name: "NV cache spun up 0x41", powerMode: 0x41, wantSkip: map[string]int64{}},
		{name: "idle 0x80", powerMode: 0x80, wantSkip: map[string]int64{}},
		{name: "idle_c 0x83", powerMode: 0x83, wantSkip: map[string]int64{}},
		{name: "active or idle 0xFF", powerMode: 0xFF, wantSkip: map[string]int64{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bus := newBus()
			drive := smarttest.HealthyATA("EXAMPLE-SN-0001")
			drive.PowerMode = tc.powerMode
			link := addCAM(bus, "ada0", drive)
			h := newHarness(t, bus)

			md := h.scrape()

			assert.Equal(t, tc.wantSkip, h.skipped(t))
			if len(tc.wantSkip) > 0 {
				assert.Equal(t, 0, md.MetricCount(), "a skipped drive reports no series")
				assert.Equal(t, []uint8{0xE5}, link.sentCommands())
				assert.Equal(t, []uint8{0xE5}, drive.Commands())
				return
			}
			assert.NotEmpty(t, points(md, "hw.temperature"))
		})
	}
}

func TestCAMScrape_AnNVMeControllerIsCountedAsUnsupportedAndTheSataDriveReports(t *testing.T) {
	bus := newBus()
	addCAM(bus, "ada0", smarttest.HealthyATA("EXAMPLE-SN-0001"))
	bus.devs = append(bus.devs, device{name: "nvme0", kind: kindNVMe})
	bus.openErr["nvme0"] = errNVMeNotRead()
	h := newHarness(t, bus)

	md := h.scrape()

	assert.NotEmpty(t, points(md, "hw.temperature"))
	assert.Equal(t, map[string]int64{"unsupported": 1}, h.skipped(t))
}

func TestCAMScrape_APassDeviceThatRefusesTheCommandIsUnsupportedNotAnError(t *testing.T) {
	bus := newBus()
	link := addCAM(bus, "ada0", smarttest.HealthyATA("EXAMPLE-SN-0001"))
	link.camStatus, link.ataStatus, link.errReg = statusATAError, 0x51, 0x04
	h := newHarness(t, bus)

	md := h.scrape()

	assert.Equal(t, 0, md.MetricCount())
	assert.Equal(t, map[string]int64{"unsupported": 1}, h.skipped(t))
}
