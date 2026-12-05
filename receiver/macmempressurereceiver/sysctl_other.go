//go:build !darwin

// Copyright 2026 V-Lad
// SPDX-License-Identifier: Apache-2.0

package macmempressurereceiver

import "errors"

// readSysctl always fails: the values exist on macOS only.
func readSysctl(string) (uint32, error) {
	return 0, errors.New("not supported on this platform")
}
