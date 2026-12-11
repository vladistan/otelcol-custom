// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package hwmapprocessor

import (
	"fmt"

	"github.com/vladistan/otelcol-custom/shape/lookup"
)

// hostRow is one row of the hosts table file.
type hostRow struct {
	// Host is a glob matched against the resource attribute host.name.
	Host string `yaml:"host"`
	// IndexNames maps a sensor index to the hw.name of that sensor on this host.
	IndexNames map[string]string `yaml:"index_names"`
	// Resource holds fixed resource attributes such as hw.model.
	Resource map[string]string `yaml:"resource"`
}

// loadHosts reads the hosts table through the common loader. A row with an empty resource key fails the
// load as well.
func loadHosts(path string) (*lookup.Table[hostRow], error) {
	var bad error
	t, err := lookup.Load(path, func(r hostRow) string {
		if _, empty := r.Resource[""]; empty && bad == nil {
			bad = fmt.Errorf("hosts table %s: row with glob %q has a resource with an empty key", path, r.Host)
		}
		return r.Host
	}, true)
	if err != nil {
		return nil, err
	}
	return t, bad
}
