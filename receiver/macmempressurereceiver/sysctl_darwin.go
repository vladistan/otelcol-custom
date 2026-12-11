// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

//go:build darwin

package macmempressurereceiver

import "golang.org/x/sys/unix"

// readSysctl reads one unsigned 32-bit sysctl value by name.
func readSysctl(name string) (uint32, error) {
	return unix.SysctlUint32(name)
}
