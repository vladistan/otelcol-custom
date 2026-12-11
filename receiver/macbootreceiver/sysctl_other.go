// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

//go:build !darwin

package macbootreceiver

import (
	"context"
	"errors"
	"time"
)

// readBootTime always fails: the sysctl exists on macOS only.
func readBootTime() (time.Time, error) {
	return time.Time{}, errors.New("not supported on this platform")
}

// readShutdownCause always fails: `log show` exists on macOS only.
func readShutdownCause(context.Context) (int, error) {
	return 0, errors.New("not supported on this platform")
}
