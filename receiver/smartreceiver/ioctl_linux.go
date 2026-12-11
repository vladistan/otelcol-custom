// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package smartreceiver

import (
	"errors"
	"fmt"
	"io/fs"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/vladistan/otelcol-custom/receiver/smartdecode"
)

// mapOpenErr maps the error of opening a device file. A refusal here is a missing file permission, not
// a missing capability: the process needs read access to the file before the ioctl is tried.
func mapOpenErr(err error) error {
	if errors.Is(err, unix.EPERM) || errors.Is(err, unix.EACCES) || errors.Is(err, fs.ErrPermission) {
		return fmt.Errorf("%w: %w: %v", smartdecode.ErrFileAccess, smartdecode.ErrPermission, err)
	}
	return mapErrno(err)
}

// ioctlFunc issues one ioctl and returns the value the call returned: an NVMe admin command returns its
// status there. Tests replace it.
type ioctlFunc func(fd int, req uintptr, arg unsafe.Pointer) (int, error)

// sysIoctl issues an ioctl through x/sys/unix, retrying when a signal interrupts it.
func sysIoctl(fd int, req uintptr, arg unsafe.Pointer) (int, error) {
	for {
		r, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), req, uintptr(arg))
		switch errno {
		case 0:
			return int(r), nil
		case unix.EINTR:
			continue
		default:
			return int(r), errno
		}
	}
}

// mapErrno turns the errors of the open and ioctl calls into the decoder errors callers match on.
func mapErrno(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, unix.EPERM), errors.Is(err, unix.EACCES), errors.Is(err, fs.ErrPermission):
		return fmt.Errorf("%w: %v", smartdecode.ErrPermission, err)
	case errors.Is(err, unix.ETIMEDOUT):
		return fmt.Errorf("%w: %v", smartdecode.ErrTimeout, err)
	case errors.Is(err, unix.ENOTTY), errors.Is(err, unix.EINVAL), errors.Is(err, unix.ENODEV),
		errors.Is(err, unix.ENXIO), errors.Is(err, unix.EOPNOTSUPP):
		return fmt.Errorf("%w: %v", smartdecode.ErrUnsupported, err)
	}
	return err
}
