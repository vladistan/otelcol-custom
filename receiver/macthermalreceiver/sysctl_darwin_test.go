//go:build darwin

// Copyright 2026 V-Lad
// SPDX-License-Identifier: Apache-2.0

package macthermalreceiver

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestReadSysctlOnDarwin_FailsForAnUnknownName(t *testing.T) {
	_, err := readSysctl("kern.no_such_value")

	assert.Error(t, err)
}
