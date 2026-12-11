// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

//go:build freebsd

package smartreceiver

import (
	"errors"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vladistan/otelcol-custom/receiver/smartdecode"
)

func TestFreeBSDBus_DiscoverListsTheAdaDrivesAndTheNVMeControllers(t *testing.T) {
	b := &systemBus{devDir: "/dev", list: func(string) ([]string, error) {
		return []string{"ada1", "ada0", "ada0p1", "nvme0", "pass0", "xpt0"}, nil
	}}

	devs, err := b.discover()

	require.NoError(t, err)
	var got []string
	for _, d := range devs {
		got = append(got, d.name)
	}
	assert.Equal(t, []string{"ada0", "ada1", "nvme0"}, got)
}

func TestFreeBSDBus_ADirectoryThatDoesNotListIsAnError(t *testing.T) {
	b := &systemBus{devDir: "/dev", list: func(string) ([]string, error) { return nil, errors.New("no such directory") }}

	_, err := b.discover()

	assert.Error(t, err)
}

func TestFreeBSDBus_OpenATAAsksXptForThePassDeviceAndOpensIt(t *testing.T) {
	var opened []string
	b := &systemBus{
		devDir: "/dev",
		open:   func(path string, _ int) (int, error) { opened = append(opened, path); return 10 + len(opened), nil },
		closeF: func(int) error { return nil },
		ioctl: func(_ int, req uintptr, arg unsafe.Pointer) error {
			if req != camIoctlGetPassthru {
				return errors.New("unexpected request")
			}
			ccb := unsafe.Slice((*byte)(arg), camCCBSize)
			copy(ccb[camOffPeriphName:], "pass\x00")
			camLE.PutUint32(ccb[camOffUnitNumber:], 4)
			return nil
		},
	}

	tr, closer, err := b.openATA("ada1", time.Second)

	require.NoError(t, err)
	require.NoError(t, closer.Close())
	assert.NotNil(t, tr)
	assert.Equal(t, []string{"/dev/xpt0", "/dev/pass4"}, opened)
}

func TestFreeBSDBus_OpenATARefusesANameThatIsNotAnAdaDrive(t *testing.T) {
	b := &systemBus{devDir: "/dev"}

	for _, name := range []string{"nvme0", "da0", "ada0p1", ""} {
		_, _, err := b.openATA(name, time.Second)

		assert.ErrorIs(t, err, smartdecode.ErrUnsupported, name)
	}
}

func TestFreeBSDBus_AFileRefusalOnTheControlDeviceNamesTheFileAccess(t *testing.T) {
	b := &systemBus{
		devDir: "/dev",
		open:   func(string, int) (int, error) { return 0, syscall.EACCES },
	}

	_, _, err := b.openATA("ada0", time.Second)

	assert.ErrorIs(t, err, smartdecode.ErrPermission)
	assert.ErrorIs(t, err, smartdecode.ErrFileAccess)
}

func TestFreeBSDBus_OpenNVMeIsUnsupportedForNow(t *testing.T) {
	b := &systemBus{devDir: "/dev"}

	_, _, err := b.openNVMe("nvme0", time.Second)

	assert.ErrorIs(t, err, smartdecode.ErrUnsupported)
}
