// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// Package thresholdprocessor drops number data points below a per-metric threshold and, when asked,
// the system.pressure.* points that cgroup series duplicate. It replaces the OTTL filters of the
// process and pressure pipelines.
package thresholdprocessor // import "github.com/vladistan/otelcol-custom/processor/thresholdprocessor"
