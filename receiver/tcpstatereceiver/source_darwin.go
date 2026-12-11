// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

//go:build darwin

package tcpstatereceiver

import (
	"errors"

	"golang.org/x/sys/unix"
)

// listRetries is how often the socket list is read again when the table grows between the size
// query and the read, which the kernel reports as ENOMEM.
const listRetries = 3

func newPlatformSource() source {
	return &pcbSource{readList: readPCBList, readPort: unix.SysctlUint32}
}

func readPCBList() ([]byte, error) {
	var (
		buf []byte
		err error
	)
	for range listRetries {
		buf, err = unix.SysctlRaw("net.inet.tcp.pcblist_n")
		if !errors.Is(err, unix.ENOMEM) {
			break
		}
	}
	return buf, err
}
