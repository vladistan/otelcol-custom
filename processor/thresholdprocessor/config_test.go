// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package thresholdprocessor

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidate_NamesTheBadKey(t *testing.T) {
	cases := map[string]struct {
		cfg  Config
		want string
	}{
		"empty metric name": {Config{Thresholds: map[string]float64{"": 1}}, "thresholds: metric name must not be empty"},
		"negative":          {Config{Thresholds: map[string]float64{"process.cpu.time": -1}}, `thresholds["process.cpu.time"]: must not be negative`},
		"nan":               {Config{Thresholds: map[string]float64{"process.cpu.time": math.NaN()}}, `thresholds["process.cpu.time"]: must be a finite number`},
		"inf":               {Config{Thresholds: map[string]float64{"process.cpu.time": math.Inf(1)}}, `thresholds["process.cpu.time"]: must be a finite number`},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			err := c.cfg.Validate()
			require.Error(t, err)
			assert.Contains(t, err.Error(), c.want)
		})
	}
}

func TestValidate_GoodTablesAndZeroThreshold_Pass(t *testing.T) {
	for _, table := range []map[string]float64{linuxTable, windowsTable, hourlyTable, {"process.cpu.time": 0}, nil} {
		assert.NoError(t, (&Config{Thresholds: table}).Validate())
	}
}

func TestValidate_ReportsEveryBadKey(t *testing.T) {
	err := (&Config{Thresholds: map[string]float64{"a": -1, "b": -2}}).Validate()

	require.Error(t, err)
	assert.Contains(t, err.Error(), `thresholds["a"]`)
	assert.Contains(t, err.Error(), `thresholds["b"]`)
}
