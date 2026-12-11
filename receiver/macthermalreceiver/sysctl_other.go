// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

//go:build !darwin

package macthermalreceiver

import "errors"

// readSysctl always fails: the value exists on macOS only.
func readSysctl(string) (uint32, error) {
	return 0, errors.New("not supported on this platform")
}
