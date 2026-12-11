// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

//go:build freebsd && !amd64

package smartreceiver

// The request layout and the byte order are those of FreeBSD 13 amd64; this file stops the build on any
// other architecture until its headers are checked.
var _ int = "the smart receiver on FreeBSD supports amd64 only"
