// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// Package heartbeatreceiver emits a gauge every collection interval so a gap
// query can tell a host that hung from a collector that stalled. The point
// carries the time the receiver started.
package heartbeatreceiver // import "github.com/vladistan/otelcol-custom/receiver/heartbeatreceiver"
