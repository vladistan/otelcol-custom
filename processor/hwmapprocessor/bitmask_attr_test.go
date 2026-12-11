// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// cspell:ignore hwmap hwmapprocessor

package hwmapprocessor

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const stateAttr = "printer.error.state"

// attrRule reads the flags from the resource attribute "printer.error.raw".
func attrRule(octets int) Rule {
	r := octetRule(2)
	r.Bitmask.Octets = octets
	r.Bitmask.FromAttribute = "printer.error.raw"
	if octets == 1 {
		r.Bitmask.Bits = map[string]string{"0": "lowPaper", "1": "noPaper", "5": "jammed"}
	}
	return r
}

func states(pts []flat) []string {
	var s []string
	for _, p := range pts {
		s = append(s, p.attrs[stateAttr])
	}
	return s
}

func runRaw(h *harness, raw []byte) []flat {
	return h.run(build(map[string]string{"printer.error.raw": string(raw)}, gaugeOf("test.printer.error", "1", ip(3))))
}

func TestBitmaskAttr_BytesGiveBitsInOctetOrder(t *testing.T) {
	cases := []struct {
		name string
		raw  []byte
		want []string
	}{
		{"high bit of first octet", []byte{0x80, 0x00}, []string{"lowPaper"}},
		{"high bit of second octet", []byte{0x00, 0x80}, []string{"inputTrayMissing"}},
		{"one octet", []byte{0x40}, nil},
		{"zero", []byte{0x00}, nil},
		{"two bits", []byte{0x80, 0x02}, []string{"overduePreventMaint", "lowPaper"}},
	}
	for _, c := range cases {
		h := newHarness(t, &Config{Rules: []Rule{attrRule(0)}})

		got := runRaw(h, c.raw)

		assert.Equal(t, c.want, states(named(got, "printer.error")), c.name)
		assert.Empty(t, named(got, "test.printer.error"), c.name+": carrier consumed")
	}
}

func TestBitmaskAttr_SecondBitOfOneOctet(t *testing.T) {
	h := newHarness(t, &Config{Rules: []Rule{attrRule(1)}})

	got := runRaw(h, []byte{0x40})

	assert.Equal(t, []string{"noPaper"}, states(named(got, "printer.error")))
}

func TestBitmaskAttr_InvalidUTF8BytesSurvive(t *testing.T) {
	h := newHarness(t, &Config{Rules: []Rule{attrRule(0)}})

	a := states(named(runRaw(h, []byte{0x80, 0x00}), "printer.error"))
	b := states(named(runRaw(h, []byte{0x00, 0x80}), "printer.error"))

	assert.Equal(t, []string{"lowPaper"}, a)
	assert.Equal(t, []string{"inputTrayMissing"}, b)
}

func TestBitmaskAttr_ZeroGivesNoPointAndNoCount(t *testing.T) {
	h := newHarness(t, &Config{Rules: []Rule{attrRule(0)}})

	got := runRaw(h, []byte{0x00, 0x00})

	assert.Empty(t, named(got, "printer.error"))
	assert.Equal(t, int64(0), h.counter(unmappedBitsName, "", ""))
	assert.Equal(t, int64(0), h.counter(unmappedPointsName, "", ""))
}

func TestBitmaskAttr_UnnamedBitIsCounted(t *testing.T) {
	h := newHarness(t, &Config{Rules: []Rule{attrRule(0)}})

	got := runRaw(h, []byte{0x00, 0x40})

	assert.Empty(t, named(got, "printer.error"))
	assert.Equal(t, int64(1), h.counter(unmappedBitsName, "rule", "printer.error"))
}

func TestBitmaskAttr_WrongLengthKeepsCarrierAndCounts(t *testing.T) {
	for _, raw := range [][]byte{{}, {0x80, 0x00, 0x00}} {
		h := newHarness(t, &Config{Rules: []Rule{attrRule(0)}})

		got := runRaw(h, raw)

		assert.Empty(t, named(got, "printer.error"))
		assert.Len(t, named(got, "test.printer.error"), 1)
		assert.Equal(t, int64(1), h.counter(unmappedPointsName, "metric", "test.printer.error"))
	}
}

func TestBitmaskAttr_OctetsSettingFixesLength(t *testing.T) {
	h := newHarness(t, &Config{Rules: []Rule{attrRule(2)}})

	got := runRaw(h, []byte{0x80})

	assert.Empty(t, named(got, "printer.error"))
	assert.Len(t, named(got, "test.printer.error"), 1)
	assert.Equal(t, int64(1), h.counter(unmappedPointsName, "metric", "test.printer.error"))
}

func TestBitmaskAttr_MissingAttributeKeepsCarrierAndCounts(t *testing.T) {
	h := newHarness(t, &Config{Rules: []Rule{attrRule(0)}})

	got := h.run(build(nil, gaugeOf("test.printer.error", "1", ip(3))))

	assert.Empty(t, named(got, "printer.error"))
	assert.Len(t, named(got, "test.printer.error"), 1)
	assert.Equal(t, int64(1), h.counter(unmappedPointsName, "metric", "test.printer.error"))
}

func TestBitmaskAttr_PointAttributeIsUsedWhenResourceHasNone(t *testing.T) {
	h := newHarness(t, &Config{Rules: []Rule{attrRule(0)}})

	got := h.run(build(nil, gaugeOf("test.printer.error", "1", ip(3, "printer.error.raw", string([]byte{0x80, 0x00})))))

	assert.Equal(t, []string{"lowPaper"}, states(named(got, "printer.error")))
}

func TestBitmaskAttr_ResourceWinsOverPointAttribute(t *testing.T) {
	h := newHarness(t, &Config{Rules: []Rule{attrRule(0)}})

	got := h.run(build(map[string]string{"printer.error.raw": string([]byte{0x80, 0x00})},
		gaugeOf("test.printer.error", "1", ip(3, "printer.error.raw", string([]byte{0x00, 0x80})))))

	assert.Equal(t, []string{"lowPaper"}, states(named(got, "printer.error")))
}

func TestBitmaskAttr_ValidateRefusesBitBeyondTwoOctets(t *testing.T) {
	r := attrRule(0)
	r.Bitmask.Bits["16"] = "tooHigh"

	err := (&Config{Rules: []Rule{r}}).Validate()

	require.Error(t, err)
}
