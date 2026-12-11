// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

//go:build !linux && !darwin

package tcpstatereceiver

import "errors"

// unsupported is the source on a platform with no table reader; the receiver is not in the
// manifests of those platforms, and a host that loads it anyway logs one warning per failed read.
type unsupported struct{}

var errUnsupported = errors.New("the TCP state receiver supports Linux and macOS only")

func (unsupported) sockets() ([]socket, error)   { return nil, errUnsupported }
func (unsupported) portRange() (int, int, error) { return 0, 0, errUnsupported }

func newPlatformSource() source { return unsupported{} }
