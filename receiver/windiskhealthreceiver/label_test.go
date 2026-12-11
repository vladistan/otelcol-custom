// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package windiskhealthreceiver

import (
	"fmt"
	"strings"
	"testing"
	"unicode"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/pmetric"

	"github.com/vladistan/otelcol-custom/receiver/hwschema"
	"github.com/vladistan/otelcol-custom/receiver/smartdecode"
	"github.com/vladistan/otelcol-custom/receiver/smartdecode/smarttest"
)

// badBytes is the reported pattern: a leading 0x01, an interior NUL and a run of U+FFFD.
// INVENTED: no raw IDENTIFY dump exists yet; the lengths follow the report (18 to 30 bytes).
const (
	inventedModel  = "\x01ACME\x00 SSD\xef\xbf\xbd\xef\xbf\xbd\xef\xbf\xbd 512" // 24 bytes
	inventedSerial = "\x01SN\x0012\xef\xbf\xbd\xef\xbf\xbd34"                   // 15 bytes + padding
	onlyBad        = "\x01\x00\x02\xef\xbf\xbd\xef\xbf\xbd\x1f"
)

func ataWith(model, serial string, wwn uint64) *smarttest.ATA {
	a := smarttest.HealthyATA("unused")
	a.Identify = smarttest.IdentifyBuffer(smarttest.IdentifySpec{
		Model: model, Serial: serial, Firmware: "F1", Sectors: 1000, Rotation: 1, WWN: wwn,
		SMARTSupported: true, SMARTEnabled: true,
	})
	return a
}

// diskPoints returns the data point attributes of every hw.status, hw.temperature and hw.physical_disk.* metric.
func diskPoints(md pmetric.Metrics) map[string][]map[string]any {
	out := map[string][]map[string]any{}
	rms := md.ResourceMetrics()
	for i := 0; i < rms.Len(); i++ {
		sms := rms.At(i).ScopeMetrics()
		for j := 0; j < sms.Len(); j++ {
			ms := sms.At(j).Metrics()
			for k := 0; k < ms.Len(); k++ {
				m := ms.At(k)
				if m.Name() != hwschema.MetricStatus && m.Name() != hwschema.MetricTemperature &&
					!strings.HasPrefix(m.Name(), "hw.physical_disk.") {
					continue
				}
				var dps pmetric.NumberDataPointSlice
				if m.Type() == pmetric.MetricTypeSum {
					dps = m.Sum().DataPoints()
				} else {
					dps = m.Gauge().DataPoints()
				}
				for d := 0; d < dps.Len(); d++ {
					out[m.Name()] = append(out[m.Name()], dps.At(d).Attributes().AsRaw())
				}
			}
		}
	}
	return out
}

func assertNoBadRunes(t *testing.T, pts map[string][]map[string]any) {
	t.Helper()
	for name, list := range pts {
		for _, attrs := range list {
			for k, v := range attrs {
				for _, r := range v.(string) {
					if unicode.IsControl(r) || r == '�' {
						t.Errorf("%s %s = %q holds %U", name, k, v, r)
					}
				}
			}
		}
	}
}

func scrapeDisk(t *testing.T, ata smartdecode.ATATransport) map[string][]map[string]any {
	t.Helper()
	b := newFakeBus()
	b.add("PhysicalDrive0", sataDisk(ata))
	return diskPoints(newHarness(t, b).scrape())
}

// The reported pattern gives clean labels and every series stays.
func TestReportedPatternGivesCleanLabelsOnEverySeries(t *testing.T) {
	pts := scrapeDisk(t, ataWith(inventedModel, inventedSerial, 0))
	assertNoBadRunes(t, pts)
	for _, name := range []string{hwschema.MetricStatus, hwschema.MetricTemperature, hwschema.MetricPhysicalDiskSize} {
		require.NotEmpty(t, pts[name], "%s must still be emitted", name)
		for _, attrs := range pts[name] {
			assert.Equal(t, "SN1234", attrs[hwschema.AttrID])
			assert.Equal(t, "SN1234", attrs[hwschema.AttrSerialNumber])
			assert.Equal(t, "PhysicalDrive0", attrs[hwschema.AttrName])
			if name == hwschema.MetricPhysicalDiskSize {
				assert.Equal(t, "ACME SSD 512", attrs[hwschema.AttrModel])
			}
		}
	}
}

// A label of only bad bytes is omitted; hw.id falls back to the WWN, then to the device name.
func TestOnlyBadBytesOmitsTheLabelAndIDFallsBack(t *testing.T) {
	const inventedWWN uint64 = 0x5000c500a1b2c3d4
	withWWN := scrapeDisk(t, ataWith(inventedModel, onlyBad, inventedWWN))
	assertNoBadRunes(t, withWWN)
	require.NotEmpty(t, withWWN[hwschema.MetricStatus])
	for _, attrs := range withWWN[hwschema.MetricStatus] {
		assert.Equal(t, fmt.Sprintf("%016x", inventedWWN), attrs[hwschema.AttrID])
		assert.NotContains(t, attrs, hwschema.AttrSerialNumber)
	}
	noWWN := scrapeDisk(t, ataWith(onlyBad, onlyBad, 0))
	assertNoBadRunes(t, noWWN)
	require.NotEmpty(t, noWWN[hwschema.MetricStatus])
	for _, attrs := range noWWN[hwschema.MetricStatus] {
		assert.Equal(t, "PhysicalDrive0", attrs[hwschema.AttrID])
		assert.NotContains(t, attrs, hwschema.AttrSerialNumber)
	}
}

// Printable labels are unchanged and the series stay.
func TestPrintableLabelsUnchanged(t *testing.T) {
	pts := scrapeDisk(t, ataWith("ACME SSD", "WD-1234", 0))
	for _, name := range []string{hwschema.MetricStatus, hwschema.MetricTemperature, hwschema.MetricPhysicalDiskSize} {
		require.NotEmpty(t, pts[name], name)
		for _, attrs := range pts[name] {
			assert.Equal(t, "WD-1234", attrs[hwschema.AttrID])
			assert.Equal(t, "WD-1234", attrs[hwschema.AttrSerialNumber])
		}
	}
}

// An empty label is omitted, not written empty.
func TestIdentPut_OmitsEmptyLabels(t *testing.T) {
	attrs := pcommon.NewMap()
	ident{id: onlyBad, name: "PhysicalDrive0", model: onlyBad, serial: onlyBad, firmware: " \x00", wwn: onlyBad}.put(attrs)
	got := attrs.AsRaw()
	assert.Equal(t, "PhysicalDrive0", got[hwschema.AttrID])
	for _, k := range []string{hwschema.AttrModel, hwschema.AttrSerialNumber, hwschema.AttrFirmwareVersion} {
		assert.NotContains(t, got, k)
	}
}
