// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// cspell:ignore hwmap hwmapprocessor

package hwmapprocessor

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/pdata/pmetric"
)

// diskStatusRule is an invented QNAP-style rule: the status column text gives hw.status and, from the
// same point, a presence gauge.
func diskStatusRule() Rule {
	return Rule{
		Name:   "disk.status",
		Match:  Match{Metric: "test.disk.status"},
		Target: "hw.status",
		Labels: map[string]string{"hw.type": "disk", "hw.id": "{disk.index}"},
		Status: &Status{
			Source: "attribute", Attribute: "status.text",
			Map: map[string]string{"Ready": "ok", "Warning": "degraded", "Error": "failed"},
		},
		Also: []Also{{
			Target:    "hw.presence",
			Labels:    map[string]string{"hw.type": "disk", "hw.id": "{disk.index}"},
			EnumGauge: &EnumGauge{Source: "attribute", Attribute: "status.text", On: []string{"Ready", "Warning", "Error"}},
		}},
	}
}

// The raw value Warning gives hw.status with hw.state and a presence output.
func TestAlso_WarningGivesStatusWithStateAndPresence(t *testing.T) {
	h := newHarness(t, &Config{Rules: []Rule{diskStatusRule()}})

	got := h.run(build(nil, gaugeOf("test.disk.status", "", ip(0, "disk.index", "3", "status.text", "Warning"))))

	status := named(got, "hw.status")
	require.Len(t, status, 3)
	for _, p := range status {
		want := 0.0
		if p.attrs["hw.state"] == "degraded" {
			want = 1
		}
		assert.Equal(t, want, p.value, p.attrs["hw.state"])
		assert.Equal(t, "3", p.attrs["hw.id"])
	}
	presence := named(got, "hw.presence")
	require.Len(t, presence, 1)
	assert.Equal(t, 1.0, presence[0].value)
	assert.Equal(t, "Warning", presence[0].attrs["hw.state"])
	assert.Equal(t, "3", presence[0].attrs["hw.id"])
	assert.Empty(t, named(got, "test.disk.status"), "the source point is consumed once")
}

// Every output keeps the metric type and the timestamps.
func TestAlso_OutputsKeepTypeAndTimestamps(t *testing.T) {
	r := Rule{
		Name: "errs", Match: Match{Metric: "test.errors"}, Target: "hw.network.errors",
		Also: []Also{{Target: "hw.network.errors.copy", Unit: "{error}", Constants: map[string]string{"copy": "yes"}}},
	}
	h := newHarness(t, &Config{Rules: []Rule{r}})
	src := spec{name: "test.errors", unit: "{error}", sum: true, monotonic: true, pts: []pt{
		{value: 7, isInt: true, attrs: map[string]string{"if": "a"}, ts: 2000, startTS: 1000},
	}}

	got := h.run(build(nil, src))

	for _, name := range []string{"hw.network.errors", "hw.network.errors.copy"} {
		p := named(got, name)
		require.Len(t, p, 1, name)
		assert.Equal(t, pmetric.MetricTypeSum, p[0].kind, name)
		assert.Equal(t, pmetric.AggregationTemporalityCumulative, p[0].temporality, name)
		assert.True(t, p[0].monotonic, name)
		assert.Equal(t, int64(2000), p[0].ts, name)
		assert.Equal(t, int64(1000), p[0].startTS, name)
		assert.Equal(t, 7.0, p[0].value, name)
	}
	assert.Equal(t, "yes", named(got, "hw.network.errors.copy")[0].attrs["copy"])
	assert.NotContains(t, named(got, "hw.network.errors")[0].attrs, "copy")
}

func TestAlso_OwnScaleAndUnit(t *testing.T) {
	scale := 0.001
	r := Rule{
		Name: "t", Match: Match{Metric: "test.t"}, Target: "hw.temperature", Unit: "Cel",
		Also: []Also{{Target: "hw.temperature.raw", Unit: "1", Scale: &scale}},
	}
	h := newHarness(t, &Config{Rules: []Rule{r}})

	got := h.run(build(nil, gaugeOf("test.t", "1", ip(40000))))

	assert.Equal(t, 40000.0, named(got, "hw.temperature")[0].value)
	assert.InDelta(t, 40.0, named(got, "hw.temperature.raw")[0].value, 1e-9)
	assert.Equal(t, "Cel", named(got, "hw.temperature")[0].unit)
}

func TestAlso_DroppedSourceGivesNoOutputs(t *testing.T) {
	zero := 0.0
	r := Rule{
		Name: "t", Match: Match{Metric: "test.t"}, Target: "hw.a", DropWhenValue: &zero,
		Also: []Also{{Target: "hw.b"}},
	}
	h := newHarness(t, &Config{Rules: []Rule{r}})

	got := h.run(build(nil, gaugeOf("test.t", "1", ip(0))))

	assert.Empty(t, got)
}

// An also entry with no target fails Validate.
func TestAlso_EntryWithNoTargetFailsValidate(t *testing.T) {
	r := diskStatusRule()
	r.Also[0].Target = ""

	err := (&Config{Rules: []Rule{r}}).Validate()

	require.Error(t, err)
	assert.Contains(t, err.Error(), `"disk.status"`)
	assert.Contains(t, err.Error(), "also[1]")
	assert.Contains(t, err.Error(), "target is missing")
}

func TestAlso_ValidateRejectsBadEntries(t *testing.T) {
	zero := 0.0
	cases := map[string]func(*Also){
		"unknown unit":    func(a *Also) { a.Unit = "furlong" },
		"bad scale":       func(a *Also) { a.Scale = &zero },
		"status and enum": func(a *Also) { a.Status = &Status{}; a.EnumGauge = &EnumGauge{On: []string{"1"}} },
		"bad template":    func(a *Also) { a.Labels = map[string]string{"k": "{open"} },
	}
	for name, mutate := range cases {
		r := diskStatusRule()
		mutate(&r.Also[0])

		err := (&Config{Rules: []Rule{r}}).Validate()

		require.Error(t, err, name)
		assert.Contains(t, err.Error(), "also[1]", name)
	}
	assert.NoError(t, (&Config{Rules: []Rule{diskStatusRule()}}).Validate())
}
