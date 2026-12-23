// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// Package windowseventlogcapreceiver runs the contrib windowseventlog receiver with its
// Error log records limited, so a vanished channel does not log once per poll.
package windowseventlogcapreceiver
