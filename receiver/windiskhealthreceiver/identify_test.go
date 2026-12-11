// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package windiskhealthreceiver

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap/zapcore"

	"github.com/vladistan/otelcol-custom/receiver/hwschema"
	"github.com/vladistan/otelcol-custom/receiver/smartdecode"
	"github.com/vladistan/otelcol-custom/receiver/smartdecode/smarttest"
)

// namespacePage is an INVENTED Identify Namespace page: the size, capacity and use counts in blocks, the
// feature byte and format count, the capacity in bytes at 48 and two LBA formats.
func namespacePage(size, capacity, used, total uint64, features byte) []byte {
	b := make([]byte, nvmeIdentifyBytes)
	littleEndian.PutUint64(b[0:], size)
	littleEndian.PutUint64(b[8:], capacity)
	littleEndian.PutUint64(b[16:], used)
	b[24], b[25] = features, 1
	littleEndian.PutUint64(b[48:], total)
	b[130], b[134] = 9, 12
	return b
}

// controllerBytes is an INVENTED Identify Controller page with the three string fields written as given.
func controllerBytes(serial, model, firmware string) []byte {
	b := make([]byte, nvmeIdentifyBytes)
	copy(b[4:24], serial)
	copy(b[24:64], model)
	copy(b[64:72], firmware)
	return b
}

func TestControllerPage_RejectsNamespacePages(t *testing.T) {
	sizes := map[string]uint64{
		"one block":                           1,
		"small":                               2_000_000,
		"4 TB at 512 B":                       7_814_037_168,
		"capacity bytes that read as letters": 0x41424344,
		"capacity bytes of spaces and NULs":   0x20000000,
		"capacity of four spaces":             0x20202020,
		"high size bytes read as letters":     0x00414243_00000800,
		"high size and capacity read as text": 0x00414243_44454647,
		"size with every low byte a space":    0x20_20202020,
	}
	for name, n := range sizes {
		for _, used := range []uint64{0, n / 2, n} {
			for _, total := range []uint64{0, n * 512} {
				for _, features := range []byte{0, 1, 0x1F} {
					assert.False(t, controllerPage(namespacePage(n, n, used, total, features)),
						"%s: used %d total %d features %#x", name, used, total, features)
				}
			}
		}
	}
	assert.False(t, controllerPage(make([]byte, nvmeIdentifyBytes)), "all zero page")
}

func TestControllerPage(t *testing.T) {
	tests := []struct {
		name string
		page []byte
		want bool
	}{
		{"space padded", smarttest.NVMeIdentifyBuffer("ACME NVMe", "SN1", "FW9", 1000), true},
		{"NUL padded", controllerBytes("SN1", "ACME NVMe", "FW9"), true},
		{"leading spaces", controllerBytes("      SN1", "  ACME NVMe", " 9"), true},
		{"NULs then spaces in the tail", controllerBytes("SN1\x00\x00  ", "ACME\x00 ", "FW9"), true},
		{"full width fields", controllerBytes("12345678901234567890", "ACME NVMe model name of forty characters", "FW901234"), true},
		{"blank serial", controllerBytes("                    ", "ACME NVMe", "FW9"), true},
		{"blank firmware", controllerBytes("SN1", "ACME NVMe", ""), true},
		{"firmware is not read", controllerBytes("SN1", "ACME NVMe", "\x01\x02"), true},
		{"blank model", controllerBytes("SN1", "", "FW9"), false},
		{"NUL before text in the serial", controllerBytes("\x00SN1", "ACME NVMe", "FW9"), false},
		{"NUL inside the model", controllerBytes("SN1", "ACME\x00NVMe", "FW9"), false},
		{"control byte in the serial", controllerBytes("SN\x011", "ACME NVMe", "FW9"), false},
		{"byte above ASCII in the model", controllerBytes("SN1", "ACME\xffNVMe", "FW9"), false},
		{"DEL in the model", controllerBytes("SN1", "ACME\x7f", "FW9"), false},
		{"short buffer", make([]byte, 100), false},
		{"no buffer", nil, false},
	}
	for _, tc := range tests {
		assert.Equal(t, tc.want, controllerPage(tc.page), tc.name)
	}
}

// vmdDisk answers Identify Controller with a namespace page; the descriptor holds INVENTED strings.
func vmdDisk(desc descriptor) (*fakeSession, *smarttest.NVMe) {
	fake := smarttest.HealthyNVMe("unused")
	fake.Identify = namespacePage(0x41424344, 0x41424344, 0x1000, 0x41424344*512, 0)
	desc.busType = busNVMe
	return &fakeSession{desc: desc, temp: 44, nvme: fake}, fake
}

func TestScrape_RejectedControllerPageUsesTheDeviceDescriptor(t *testing.T) {
	b := newFakeBus()
	disk, _ := vmdDisk(descriptor{product: "ACME NVMe 512", serial: "INVENTED-SN-0001", firmware: "FW1"})
	b.add("PhysicalDrive0", disk)
	h := newHarness(t, b)

	for range 3 {
		pts := diskPoints(h.scrape())
		require.NotEmpty(t, pts[hwschema.MetricStatus])
		require.NotEmpty(t, pts[hwschema.MetricPhysicalDiskEndurance], "the health log is still read")
		assert.NotContains(t, pts, hwschema.MetricPhysicalDiskSize, "the size came from the rejected page")
		for name, list := range pts {
			for _, attrs := range list {
				assert.Equal(t, "INVENTED-SN-0001", attrs[hwschema.AttrID], name)
				assert.Equal(t, "INVENTED-SN-0001", attrs[hwschema.AttrSerialNumber], name)
				assert.Equal(t, "ACME NVMe 512", attrs[hwschema.AttrModel], name)
				assert.Equal(t, "FW1", attrs[hwschema.AttrFirmwareVersion], name)
			}
		}
	}
	warns := h.logged(zapcore.WarnLevel)
	require.Len(t, warns, 1, "one warning for the drive")
	assert.Equal(t, "PhysicalDrive0", warns[0].ContextMap()["device"])
}

func TestScrape_RejectedPageWithoutDescriptorStringsUsesTheDeviceName(t *testing.T) {
	for name, desc := range map[string]descriptor{
		"empty": {},
		"junk":  {product: "\x01\x02", serial: "\x01", firmware: "\x02"},
	} {
		b := newFakeBus()
		disk, _ := vmdDisk(desc)
		b.add("PhysicalDrive0", disk)
		pts := diskPoints(newHarness(t, b).scrape())
		require.NotEmpty(t, pts[hwschema.MetricStatus], name)
		for _, attrs := range pts[hwschema.MetricStatus] {
			assert.Equal(t, "PhysicalDrive0", attrs[hwschema.AttrID], name)
			for _, k := range []string{hwschema.AttrModel, hwschema.AttrSerialNumber, hwschema.AttrFirmwareVersion} {
				assert.NotContains(t, attrs, k, name)
			}
		}
	}
}

func TestScrape_WarnsOncePerRejectedDrive(t *testing.T) {
	b := newFakeBus()
	first, _ := vmdDisk(descriptor{serial: "INVENTED-A"})
	second, _ := vmdDisk(descriptor{serial: "INVENTED-B"})
	b.add("PhysicalDrive0", first)
	b.add("PhysicalDrive1", second)
	b.add("PhysicalDrive2", nvmeDisk(smarttest.HealthyNVMe("GOOD")))
	h := newHarness(t, b)
	h.scrape()
	h.scrape()
	assert.Len(t, h.logged(zapcore.WarnLevel), 2)
}

// A health log that fails later keeps the identity of the last full read.
func TestScrape_RejectedPageIdentityStaysWhenTheHealthLogFails(t *testing.T) {
	b := newFakeBus()
	disk, fake := vmdDisk(descriptor{serial: "INVENTED-SN-0001"})
	b.add("PhysicalDrive0", disk)
	h := newHarness(t, b)
	h.scrape()
	fake.FailWith = smartdecode.ErrUnsupported
	pts := diskPoints(h.scrape())
	require.NotEmpty(t, pts[hwschema.MetricStatus])
	for _, attrs := range pts[hwschema.MetricStatus] {
		assert.Equal(t, "INVENTED-SN-0001", attrs[hwschema.AttrID])
	}
}
