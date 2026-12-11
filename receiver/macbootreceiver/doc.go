// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// Package macbootreceiver emits the macOS boot time as one log record and one
// gauge when the collector starts, and nothing after that. The boot time comes
// from the kern.boottime sysctl. The previous shutdown cause comes from
// `log show`, which needs no root. Off macOS both reads report an error and
// nothing is emitted.
package macbootreceiver // import "github.com/vladistan/otelcol-custom/receiver/macbootreceiver"
