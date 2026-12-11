// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

//go:build freebsd

package smartreceiver

import (
	"unsafe"

	"golang.org/x/sys/unix"
)

// camIoctlFunc issues one ioctl. Tests replace it.
type camIoctlFunc func(fd int, req uintptr, arg unsafe.Pointer) error

// sysIoctl issues an ioctl through x/sys/unix, retrying when a signal interrupts it.
func sysIoctl(fd int, req uintptr, arg unsafe.Pointer) error {
	for {
		_, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), req, uintptr(arg))
		switch errno {
		case 0:
			return nil
		case unix.EINTR:
			continue
		default:
			return errno
		}
	}
}
