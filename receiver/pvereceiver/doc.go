// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// Package pvereceiver reads a Proxmox VE cluster through its HTTP API with three scrapers.
// The resources scraper polls /cluster/resources and reports nodes, guests and storages as
// pve.* metrics. The guests scraper asks the QEMU guest agent of each running guest on one
// node for filesystem usage (metrics) and for the OS, host name and addresses (change-event
// logs). The agent scraper pings the guest agent of each running guest and reports whether it
// answers, with the OS and the addresses (pve.guest.agent.* metrics). No external command is run
// and no cgo is used.
package pvereceiver // import "github.com/vladistan/otelcol-custom/receiver/pvereceiver"
