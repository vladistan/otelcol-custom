// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

//go:build darwin

package tcpstatereceiver

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestDarwinSource_ReadsTheKernelTable checks the record layout against this host's own kernel: a
// Mac with a network stack has at least one TCP socket, every port is a port number, and every
// state name is one the receiver emits.
func TestDarwinSource_ReadsTheKernelTable(t *testing.T) {
	src := newPlatformSource()

	socks, err := src.sockets()
	require.NoError(t, err)
	first, last, err := src.portRange()
	require.NoError(t, err)

	assert.NotEmpty(t, socks)
	assert.LessOrEqual(t, first, last)
	known := map[string]bool{}
	for _, s := range stateNames {
		known[s] = true
	}
	for _, s := range socks {
		assert.True(t, known[s.state], "state %q is not a known state", s.state)
	}
	assert.NotZero(t, len(countByState(socks)), "at least one state is counted")
}
