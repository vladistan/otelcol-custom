//go:build !(darwin && cgo)

// Copyright 2026 V-Lad
// SPDX-License-Identifier: Apache-2.0

package macthermalreceiver

import "errors"

// openIOKitSMC always fails: the SMC exists on macOS builds with cgo only.
func openIOKitSMC() (smcSource, error) {
	return nil, errors.New("the SMC reader needs a macOS build with cgo")
}
