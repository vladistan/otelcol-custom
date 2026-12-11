// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

//go:build freebsd

package smartreceiver

import (
	"fmt"
	"runtime"
	"unsafe"
)

// camSysLink sends requests to one open pass device.
type camSysLink struct {
	fd    int
	ioctl camIoctlFunc
}

// send puts the data address in the request, checks the request once more and issues CAMIOCOMMAND.
func (l *camSysLink) send(ccb, data []byte) error {
	if len(data) > 0 {
		camSetDataPtr(ccb, uintptr(unsafe.Pointer(&data[0])))
	}
	if err := camVerifyATA(ccb); err != nil {
		return err
	}
	err := l.ioctl(l.fd, camIoctlCommand, unsafe.Pointer(&ccb[0]))
	runtime.KeepAlive(data)
	runtime.KeepAlive(ccb)
	if err != nil {
		return fmt.Errorf("CAMIOCOMMAND: %w", err)
	}
	return nil
}
