// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

//go:build darwin

// cspell:ignore nosec

package macbootreceiver

import (
	"context"
	"errors"
	"os/exec"
	"time"

	"golang.org/x/sys/unix"
)

const logCommandTimeout = 20 * time.Second

// readBootTime reads the kern.boottime sysctl.
func readBootTime() (time.Time, error) {
	tv, err := unix.SysctlTimeval("kern.boottime")
	if err != nil {
		return time.Time{}, err
	}
	return time.Unix(int64(tv.Sec), int64(tv.Usec)*1000).UTC(), nil
}

// readShutdownCause asks `log show` for the previous shutdown cause of the last boot.
func readShutdownCause(ctx context.Context) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, logCommandTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/log", "show", "--last", "boot", "--style", "compact", // #nosec G204 -- fixed path and fixed arguments
		"--predicate", `eventMessage CONTAINS "Previous shutdown cause"`)
	out, err := cmd.Output()
	if err != nil {
		return 0, err
	}
	cause, ok := parseShutdownCause(string(out))
	if !ok {
		return 0, errors.New("no shutdown cause in the log output")
	}
	return cause, nil
}
