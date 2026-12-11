// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// Package ippreceiver polls printers over IPP and reports their state, reasons,
// marker levels, job acceptance, queue length, up time and state message as gauges named printer.ipp.*.
//
// Each printer gets one read-only Get-Printer-Attributes request per interval, sent
// from the collector process; no external command runs. The printer list is static.
//
// A request that times out is sent once more, for printers that sleep. The retry ends
// within one collection interval of the poll start and delays no other printer, because
// each printer has its own polling goroutine. printer.ipp.reachable is 0 only when the
// retry fails too; any other error is not retried.
package ippreceiver // import "github.com/vladistan/otelcol-custom/receiver/ippreceiver"
