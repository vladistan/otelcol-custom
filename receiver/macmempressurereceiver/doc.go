// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// Package macmempressurereceiver reads the macOS memory pressure level and the
// available memory percent from two sysctl values. It needs no root and runs
// no external command. Off macOS the reader reports an error and no metric is
// emitted.
package macmempressurereceiver // import "github.com/vladistan/otelcol-custom/receiver/macmempressurereceiver"
