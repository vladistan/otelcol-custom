// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package thresholdprocessor

import (
	"errors"
	"fmt"
	"math"
	"sort"

	"go.opentelemetry.io/collector/component"
)

// Config sets which data points are dropped.
type Config struct {
	// Thresholds maps a metric name to the lowest value kept. Points below it are dropped; a metric
	// without an entry passes.
	Thresholds map[string]float64 `mapstructure:"thresholds"`
	// DropCgroupPressure drops every system.pressure.* metric. Set it only in the pipeline that
	// carries the cgroup duplicates of those series.
	DropCgroupPressure bool `mapstructure:"drop_cgroup_pressure"`
}

var _ component.Config = (*Config)(nil)

// Validate names every threshold entry that is empty, negative or not finite.
func (cfg *Config) Validate() error {
	names := make([]string, 0, len(cfg.Thresholds))
	for n := range cfg.Thresholds {
		names = append(names, n)
	}
	sort.Strings(names)
	var errs []error
	for _, n := range names {
		v := cfg.Thresholds[n]
		switch {
		case n == "":
			errs = append(errs, errors.New("thresholds: metric name must not be empty"))
		case math.IsNaN(v) || math.IsInf(v, 0):
			errs = append(errs, fmt.Errorf("thresholds[%q]: must be a finite number", n))
		case v < 0:
			errs = append(errs, fmt.Errorf("thresholds[%q]: must not be negative", n))
		}
	}
	return errors.Join(errs...)
}
