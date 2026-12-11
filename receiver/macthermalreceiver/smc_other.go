// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

//go:build !(darwin && cgo)

package macthermalreceiver

import "errors"

// openIOKitSMC always fails: the SMC exists on macOS builds with cgo only.
func openIOKitSMC() (smcSource, error) {
	return nil, errors.New("the SMC reader needs a macOS build with cgo")
}
