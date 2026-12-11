// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// cspell:ignore macos

// Package macoslogstreamreceiver reads the macOS unified log from one
// long-running `log stream` child and fills the gaps after a restart with one
// `log show` backfill. Each ndjson line becomes one record in the shape of the
// contrib macosunifiedlogging receiver. It builds into the macOS edge only.
package macoslogstreamreceiver // import "github.com/vladistan/otelcol-custom/receiver/macoslogstreamreceiver"
