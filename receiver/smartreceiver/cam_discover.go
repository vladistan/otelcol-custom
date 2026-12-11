// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package smartreceiver

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"

	"github.com/vladistan/otelcol-custom/receiver/smartdecode"
)

var periphName = regexp.MustCompile(`^([a-z]+)([0-9]+)$`)

// camPeriphUnit splits a FreeBSD device name such as ada3 into the driver name and the unit number.
func camPeriphUnit(name string) (string, uint32, bool) {
	m := periphName.FindStringSubmatch(name)
	if m == nil {
		return "", 0, false
	}
	unit, err := strconv.ParseUint(m[2], 10, 32)
	if err != nil {
		return "", 0, false
	}
	return m[1], uint32(unit), true
}

// camDevices picks the drives from the names under /dev: the whole ada drives and the nvme controllers.
// Partitions, namespaces, pass devices and every other name are left out. It sends nothing to any drive.
func camDevices(names []string) []device {
	type unit struct {
		dev   device
		order uint32
	}
	var found []unit
	for _, name := range names {
		periph, n, ok := camPeriphUnit(name)
		if !ok {
			continue
		}
		switch periph {
		case "ada":
			found = append(found, unit{device{name: name, kind: kindSATA}, n})
		case "nvme":
			found = append(found, unit{device{name: name, kind: kindNVMe}, n})
		}
	}
	slices.SortFunc(found, func(a, b unit) int {
		if a.dev.kind != b.dev.kind {
			return int(a.dev.kind) - int(b.dev.kind)
		}
		return int(a.order) - int(b.order)
	})
	out := make([]device, 0, len(found))
	for _, f := range found {
		out = append(out, f.dev)
	}
	return out
}

// errNVMeNotRead is the error of opening an NVMe controller on FreeBSD, where the receiver reads
// SATA drives only. The scraper counts it as a skip with reason unsupported.
func errNVMeNotRead() error {
	return fmt.Errorf("%w: NVMe drives are not read on FreeBSD yet", smartdecode.ErrUnsupported)
}
