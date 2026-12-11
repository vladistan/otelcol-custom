// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

//go:build !darwin

package macmempressurereceiver

import "errors"

// readSysctl always fails: the values exist on macOS only.
func readSysctl(string) (uint32, error) {
	return 0, errors.New("not supported on this platform")
}
