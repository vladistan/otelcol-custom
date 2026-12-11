// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// Package macthermalreceiver reads fan speeds, CPU temperatures and CPU
// power from the SMC through IOKit, and the thermal level from a
// sysctl. It only reads, needs no root and runs no external command. It builds
// into the macOS edge, which runs with cgo on.
package macthermalreceiver // import "github.com/vladistan/otelcol-custom/receiver/macthermalreceiver"
