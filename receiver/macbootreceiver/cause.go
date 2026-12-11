// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package macbootreceiver

import (
	"regexp"
	"strconv"
)

var causePattern = regexp.MustCompile(`Previous shutdown cause: (-?\d+)`)

// parseShutdownCause returns the last shutdown cause found in the `log show` output.
func parseShutdownCause(out string) (int, bool) {
	all := causePattern.FindAllStringSubmatch(out, -1)
	if len(all) == 0 {
		return 0, false
	}
	n, err := strconv.Atoi(all[len(all)-1][1])
	if err != nil {
		return 0, false
	}
	return n, true
}
