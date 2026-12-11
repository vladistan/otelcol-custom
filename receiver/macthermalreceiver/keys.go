// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// cspell:ignore TCAD TCXC PCPT PCPC PCPR

package macthermalreceiver

// The SMC key names below come from the public Stats sensor table and from a
// key dump of a Mac Pro with a Xeon W CPU. A key the model lacks gives no point.

// keyFanCount is the ui8 key that holds the number of fans.
const keyFanCount = "FNum"

// maxFans keeps fan key names at four characters (F0Ac to F9Tg).
const maxFans = 10

// fanKinds lists the fan.kind attribute values in emit order.
var fanKinds = []string{"actual", "min", "max", "target"}

// fanKeySuffixes maps a fan.kind to the last two characters of its key.
var fanKeySuffixes = map[string]string{"actual": "Ac", "min": "Mn", "max": "Mx", "target": "Tg"}

// Each list holds candidate keys for one metric; the first valid answer wins.
// The first key of a list is the one counted when none answers. TCXC is the CPU PECI key of the Mac Pro.
var (
	dieKeys       = []string{"TC0D", "TC0F", "TC0E", "TCXC"}
	packageKeys   = []string{"TCAD"}
	proximityKeys = []string{"TC0P"}
	powerKeys     = []string{"PCPT", "PCPC", "PCPR"}
	// highSideKeys feed system.cpu.power: PC0R is the CPU input rail, not the package.
	highSideKeys = []string{"PC0R"}
)

// Readings outside these ranges are sensor placeholders, not measurements.
const (
	maxTemperatureCelsius = 150.0
	maxPowerWatts         = 1000.0
	maxFanRPM             = 20000.0
)
