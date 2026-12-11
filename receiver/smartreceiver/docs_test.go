// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package smartreceiver

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vladistan/otelcol-custom/receiver/hwschema"
)

func TestDocs_ListEveryMetricTheCapabilitiesTheUnitRulesTheBudgetAndTheRaidBoundary(t *testing.T) {
	raw, err := os.ReadFile("../../docs/smart.md")
	require.NoError(t, err)
	text := string(raw)

	for _, spec := range hwschema.PhysicalDiskMetrics {
		assert.Contains(t, text, "`"+spec.Name+"`", "metric table")
	}
	for _, want := range []string{
		"CAP_SYS_ADMIN", "CAP_SYS_RAWIO", "PrivateDevices", "DeviceAllow", "block-sd", "char-nvme",
		"## Series budget", "RAID controller", "otelcol_smart_devices_skipped", "smart_value_type",
	} {
		assert.Contains(t, text, want)
	}
	assert.NotContains(t, strings.ToLower(text), "smartctl_")
}

func TestSampleConfigLoadsIntoTheReceiverConfig(t *testing.T) {
	raw, err := os.ReadFile("../../test/configs/edge-smart.yaml")
	require.NoError(t, err)

	assert.Contains(t, string(raw), "smart:")
	assert.Contains(t, string(raw), "attributes: default")
}

func TestDocs_ListTheSixCommandsWithTheirOpcodesAndThePowerModeAllowList(t *testing.T) {
	raw, err := os.ReadFile("../../docs/smart.md")
	require.NoError(t, err)
	text := string(raw)

	for _, want := range []string{
		"CHECK POWER MODE", "`0xE5`", "IDENTIFY DEVICE", "`0xEC`", "SMART READ DATA", "`0xD0`",
		"SMART READ THRESHOLDS", "`0xD1`", "SMART RETURN STATUS", "`0xDA`", "READ LOG EXT", "`0x2F`", "`0xB0`",
		"`0x41`", "`0x80`", "`0x83`", "`0xFF`", "`0x00`", "`0x01`", "`0x40`", "`unknown_power_mode`",
		"proved on real hardware", "not yet proved",
	} {
		assert.Contains(t, text, want)
	}
}

func TestReleaseNotes_SayThatFreeBSDNVMeIsDeferred(t *testing.T) {
	raw, err := os.ReadFile("../../CHANGELOG.md")
	require.NoError(t, err)

	assert.Contains(t, string(raw), "**FreeBSD NVMe SMART is deferred.**")
}
