// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package smartreceiver

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/vladistan/otelcol-custom/receiver/smartdecode"
)

func TestCAMDevices_KeepsWholeAdaDrivesAndNVMeControllersInUnitOrder(t *testing.T) {
	names := []string{
		"ada10", "ada2", "ada0", "ada0p1", "ada0s1a", "nvme1", "nvme0", "nvme0ns1", "nvme0.0", "nda0", "nvd0",
		"da0", "cd0", "pass0", "pass1", "xpt0", "null", "zero", "console", "ada", "adaX", "ada0.eli",
	}

	devs := camDevices(names)

	var got []string
	for _, d := range devs {
		got = append(got, d.name)
	}
	assert.Equal(t, []string{"ada0", "ada2", "ada10", "nvme0", "nvme1"}, got)
	for _, d := range devs {
		if d.name[:4] == "nvme" {
			assert.Equal(t, kindNVMe, d.kind, d.name)
		} else {
			assert.Equal(t, kindSATA, d.kind, d.name)
		}
	}
}

func TestCAMDevices_AHostWithoutDrivesGivesAnEmptyList(t *testing.T) {
	assert.Empty(t, camDevices(nil))
	assert.Empty(t, camDevices([]string{"null", "zero", "xpt0"}))
}

func TestNVMeIsNotReadOnFreeBSDYetAndIsCountedAsUnsupported(t *testing.T) {
	err := errNVMeNotRead()

	assert.ErrorIs(t, err, smartdecode.ErrUnsupported)
	assert.Contains(t, err.Error(), "NVMe")
}
