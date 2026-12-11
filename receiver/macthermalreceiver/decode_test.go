// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package macthermalreceiver

import (
	"encoding/binary"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func floatBytes(value float32) []byte {
	out := make([]byte, 4)
	binary.LittleEndian.PutUint32(out, math.Float32bits(value))
	return out
}

func TestDecodeSMC_ReadsEachSupportedType(t *testing.T) {
	for name, tc := range map[string]struct {
		value smcValue
		want  float64
	}{
		"flt":             {smcValue{"flt ", floatBytes(38.25)}, 38.25},
		"sp78 positive":   {smcValue{"sp78", []byte{42, 144}}, 42.5625},
		"sp78 negative":   {smcValue{"sp78", []byte{0xFF, 0x00}}, -1},
		"fpe2":            {smcValue{"fpe2", []byte{0x1F, 0xA4}}, 2025},
		"ui8":             {smcValue{"ui8 ", []byte{4}}, 4},
		"ui16 big endian": {smcValue{"ui16", []byte{0x01, 0x02}}, 258},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := decodeSMC(tc.value)
			require.NoError(t, err)
			assert.InDelta(t, tc.want, got, 1e-6)
		})
	}
}

func TestDecodeSMC_RejectsAnUnknownTypeAWrongLengthAndANotANumber(t *testing.T) {
	for name, value := range map[string]smcValue{
		"unknown type":  {"spc3", []byte{3, 250}},
		"short flt":     {"flt ", []byte{1, 2}},
		"long sp78":     {"sp78", []byte{1, 2, 3}},
		"empty ui8":     {"ui8 ", nil},
		"not a number":  {"flt ", floatBytes(float32(math.NaN()))},
		"infinite":      {"flt ", floatBytes(float32(math.Inf(1)))},
		"empty type":    {"", []byte{1}},
		"type too long": {"flt  ", floatBytes(1)},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := decodeSMC(value)
			assert.Error(t, err)
		})
	}
}
