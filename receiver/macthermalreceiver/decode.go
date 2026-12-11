// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package macthermalreceiver

import (
	"encoding/binary"
	"fmt"
	"math"
)

// decodeSMC turns the raw bytes of an SMC key into a number.
// It knows the types the thermal keys use and rejects every other type.
func decodeSMC(value smcValue) (float64, error) {
	size := map[string]int{"flt ": 4, "sp78": 2, "fpe2": 2, "ui8 ": 1, "ui16": 2, "ui32": 4}[value.Type]
	if size == 0 {
		return 0, fmt.Errorf("smc type %q is not supported", value.Type)
	}
	if len(value.Bytes) != size {
		return 0, fmt.Errorf("smc type %q needs %d bytes, got %d", value.Type, size, len(value.Bytes))
	}
	switch value.Type {
	case "flt ":
		number := float64(math.Float32frombits(binary.LittleEndian.Uint32(value.Bytes)))
		if math.IsNaN(number) || math.IsInf(number, 0) {
			return 0, fmt.Errorf("smc value %v is not a finite number", number)
		}
		return number, nil
	case "sp78":
		return float64(int16(binary.BigEndian.Uint16(value.Bytes))) / 256, nil
	case "fpe2":
		return float64(binary.BigEndian.Uint16(value.Bytes)) / 4, nil
	case "ui8 ":
		return float64(value.Bytes[0]), nil
	case "ui16":
		return float64(binary.BigEndian.Uint16(value.Bytes)), nil
	default:
		return float64(binary.BigEndian.Uint32(value.Bytes)), nil
	}
}
