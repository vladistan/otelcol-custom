// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// cspell:ignore hwmap hwmapprocessor

package hwmapprocessor

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// printerErrorRule uses a short invented table in the style of the RFC 3805 names.
func printerErrorRule() Rule {
	return Rule{
		Name:   "printer.error",
		Match:  Match{Metric: "test.printer.error"},
		Target: "printer.error",
		Labels: map[string]string{"hw.type": "printer"},
		Bitmask: &Bitmask{
			StateAttribute: "printer.error.state",
			Bits:           map[string]string{"0": "lowPaper", "1": "noPaper", "5": "jammed"},
		},
	}
}

func TestBitmask_TwoSetBitsGiveTwoNamedPoints(t *testing.T) {
	h := newHarness(t, &Config{Rules: []Rule{printerErrorRule()}})

	got := h.run(build(nil, gaugeOf("test.printer.error", "1", ip(1|32))))

	pts := named(got, "printer.error")
	require.Len(t, pts, 2)
	assert.Equal(t, "lowPaper", pts[0].attrs["printer.error.state"])
	assert.Equal(t, "jammed", pts[1].attrs["printer.error.state"])
	for _, p := range pts {
		assert.Equal(t, 1.0, p.value)
		assert.True(t, p.isInt)
		assert.Equal(t, "printer", p.attrs["hw.type"])
	}
	assert.Empty(t, named(got, "test.printer.error"))
}

func TestBitmask_ZeroGivesNoPointAndNoCount(t *testing.T) {
	h := newHarness(t, &Config{Rules: []Rule{printerErrorRule()}})

	got := h.run(build(nil, gaugeOf("test.printer.error", "1", ip(0))))

	assert.Empty(t, named(got, "printer.error"))
	assert.Empty(t, named(got, "test.printer.error"), "the source point is consumed")
	assert.Equal(t, int64(0), h.counter(unmappedBitsName, "", ""))
}

func TestBitmask_UnnamedSetBitGivesNoPointAndIsCounted(t *testing.T) {
	h := newHarness(t, &Config{Rules: []Rule{printerErrorRule()}})

	// bit 1 is named, bits 7 and 9 are not.
	got := h.run(build(nil, gaugeOf("test.printer.error", "1", ip(2|128|512), ip(128))))

	pts := named(got, "printer.error")
	require.Len(t, pts, 1)
	assert.Equal(t, "noPaper", pts[0].attrs["printer.error.state"])
	assert.Equal(t, int64(3), h.counter(unmappedBitsName, "rule", "printer.error"))
	assert.Equal(t, 2, h.logs.Len(), "one line for each unnamed bit: 7 and 9")
}

func TestBitmask_NegativeOrFractionalValueIsUnmappedAndKept(t *testing.T) {
	h := newHarness(t, &Config{Rules: []Rule{printerErrorRule()}})

	got := h.run(build(nil, gaugeOf("test.printer.error", "1", ip(-1), dp(1.5))))

	assert.Len(t, named(got, "test.printer.error"), 2)
	assert.Equal(t, int64(2), h.counter(unmappedPointsName, "metric", "test.printer.error"))
}

func TestBitmask_ValidateRefusesBadBitRules(t *testing.T) {
	cases := map[string]func(r *Rule){
		"empty bits":       func(r *Rule) { r.Bitmask.Bits = nil },
		"bit not a number": func(r *Rule) { r.Bitmask.Bits["x"] = "a" },
		"bit too high":     func(r *Rule) { r.Bitmask.Bits["63"] = "a" },
		"empty name":       func(r *Rule) { r.Bitmask.Bits["2"] = "" },
		"with status":      func(r *Rule) { r.Status = &Status{} },
	}
	for name, mod := range cases {
		r := printerErrorRule()
		mod(&r)

		err := (&Config{Rules: []Rule{r}}).Validate()

		if assert.Error(t, err, name) {
			assert.Contains(t, err.Error(), `rule "printer.error"`, name)
		}
	}
}

// octetRule names bits in RFC 3805 order: index 0 is the high bit of the first octet.
func octetRule(octets int) Rule {
	r := printerErrorRule()
	r.Bitmask.Octets = octets
	r.Bitmask.Bits = map[string]string{"0": "lowPaper", "5": "jammed", "8": "inputTrayMissing", "14": "overduePreventMaint"}
	if octets == 1 {
		delete(r.Bitmask.Bits, "8")
		delete(r.Bitmask.Bits, "14")
	}
	return r
}

func TestBitmask_OneOctetHighBitIsIndexZero(t *testing.T) {
	h := newHarness(t, &Config{Rules: []Rule{octetRule(1)}})

	got := h.run(build(nil, gaugeOf("test.printer.error", "1", ip(0x80), ip(0x04))))

	pts := named(got, "printer.error")
	require.Len(t, pts, 2)
	assert.Equal(t, "lowPaper", pts[0].attrs["printer.error.state"])
	assert.Equal(t, "jammed", pts[1].attrs["printer.error.state"])
}

func TestBitmask_TwoOctetsSecondOctetBit(t *testing.T) {
	h := newHarness(t, &Config{Rules: []Rule{octetRule(2)}})

	got := h.run(build(nil, gaugeOf("test.printer.error", "1", ip(0x0080), ip(0x8000), ip(0x0002))))

	pts := named(got, "printer.error")
	require.Len(t, pts, 3)
	assert.Equal(t, "inputTrayMissing", pts[0].attrs["printer.error.state"])
	assert.Equal(t, "lowPaper", pts[1].attrs["printer.error.state"])
	assert.Equal(t, "overduePreventMaint", pts[2].attrs["printer.error.state"])
}

func TestBitmask_OctetZeroGivesNoPoint(t *testing.T) {
	h := newHarness(t, &Config{Rules: []Rule{octetRule(1)}})

	got := h.run(build(nil, gaugeOf("test.printer.error", "1", ip(0))))

	assert.Empty(t, named(got, "printer.error"))
	assert.Empty(t, named(got, "test.printer.error"))
	assert.Equal(t, int64(0), h.counter(unmappedBitsName, "", ""))
}

func TestBitmask_OctetValueTooWideIsUnmappedAndKept(t *testing.T) {
	h := newHarness(t, &Config{Rules: []Rule{octetRule(1)}})

	got := h.run(build(nil, gaugeOf("test.printer.error", "1", ip(0x100))))

	assert.Len(t, named(got, "test.printer.error"), 1)
	assert.Equal(t, int64(1), h.counter(unmappedPointsName, "metric", "test.printer.error"))
}

func TestBitmask_ValidateRefusesBadOctets(t *testing.T) {
	cases := map[string]func(r *Rule){
		"octets 3":          func(r *Rule) { r.Bitmask.Octets = 3 },
		"octets negative":   func(r *Rule) { r.Bitmask.Octets = -1 },
		"index beyond bits": func(r *Rule) { r.Bitmask.Octets = 1; r.Bitmask.Bits["8"] = "a" },
	}
	for name, mod := range cases {
		r := printerErrorRule()
		mod(&r)

		err := (&Config{Rules: []Rule{r}}).Validate()

		assert.Error(t, err, name)
	}
}

func alertCountRule() Rule {
	return Rule{
		Name:   "printer.alert.count",
		Match:  Match{Metric: "test.printer.alert"},
		Target: "printer.alert.count",
		Unit:   "{alert}",
		Count:  &Count{Attribute: "severity"},
		Labels: map[string]string{"hw.type": "printer"},
	}
}

func TestCount_OnePointPerSeverity(t *testing.T) {
	h := newHarness(t, &Config{Rules: []Rule{alertCountRule()}})

	got := h.run(build(nil, gaugeOf("test.printer.alert", "1",
		ip(5, "alert.index", "1", "severity", "warning"),
		ip(3, "alert.index", "2", "severity", "critical"),
		ip(9, "alert.index", "3", "severity", "warning"))))

	pts := named(got, "printer.alert.count")
	require.Len(t, pts, 2)
	assert.Equal(t, "warning", pts[0].attrs["severity"])
	assert.Equal(t, 2.0, pts[0].value)
	assert.Equal(t, "critical", pts[1].attrs["severity"])
	assert.Equal(t, 1.0, pts[1].value)
	for _, p := range pts {
		assert.True(t, p.isInt)
		assert.Equal(t, "{alert}", p.unit)
		assert.Equal(t, "printer", p.attrs["hw.type"])
		assert.NotContains(t, p.attrs, "alert.index", "the per-alert attributes do not leave")
	}
	assert.Empty(t, named(got, "test.printer.alert"))
}

func TestCount_PointWithoutTheAttributeIsKeptAndCounted(t *testing.T) {
	h := newHarness(t, &Config{Rules: []Rule{alertCountRule()}})

	got := h.run(build(nil, gaugeOf("test.printer.alert", "1", ip(1, "other", "x"))))

	assert.Empty(t, named(got, "printer.alert.count"))
	assert.Len(t, named(got, "test.printer.alert"), 1)
	assert.Equal(t, int64(1), h.counter(unmappedPointsName, "metric", "test.printer.alert"))
}

func TestCount_ValidateRefusesMissingAttribute(t *testing.T) {
	r := alertCountRule()
	r.Count.Attribute = ""

	err := (&Config{Rules: []Rule{r}}).Validate()

	require.Error(t, err)
	assert.True(t, strings.Contains(err.Error(), "count.attribute"))
}
