// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// Package ipsecreceiver reads strongSwan IKE and child SA state and emits it as
// ipsec.* metrics. It speaks the vici protocol on the charon socket and, when
// the socket is unavailable, parses `ipsec statusall` output. It is read-only,
// reads no secret and is plain portable Go.
package ipsecreceiver // import "github.com/vladistan/otelcol-custom/receiver/ipsecreceiver"
