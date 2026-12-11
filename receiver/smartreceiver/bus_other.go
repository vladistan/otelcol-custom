// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

//go:build !linux && !freebsd

package smartreceiver

import "errors"

func newSystemBus() (bus, error) {
	return nil, errors.New("the smart receiver reads disks on Linux and FreeBSD and is not available on this platform")
}
