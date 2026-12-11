// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

//go:build darwin

package macmempressurereceiver

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReadSysctlOnDarwin(t *testing.T) {
	pct, err := readSysctl(sysctlPercent)
	require.NoError(t, err)
	assert.LessOrEqual(t, pct, uint32(100))
	level, err := readSysctl(sysctlLevel)
	require.NoError(t, err)
	assert.Contains(t, []uint32{1, 2, 4}, level)

	_, err = readSysctl("kern.no_such_value")
	assert.Error(t, err)
}
