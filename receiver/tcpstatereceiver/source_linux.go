// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package tcpstatereceiver

func newPlatformSource() source {
	return &procSource{root: "/proc"}
}
