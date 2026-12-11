// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// Package tcpstatereceiver counts the TCP sockets of the host by state and reports how much of the
// ephemeral port range they use. Linux reads /proc/net/tcp and /proc/net/tcp6; macOS reads the
// kernel socket list through sysctl. Both read in process and run no command.
package tcpstatereceiver
