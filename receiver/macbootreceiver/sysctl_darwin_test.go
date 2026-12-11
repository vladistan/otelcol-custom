// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

//go:build darwin

package macbootreceiver

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReadBootTimeOnDarwin(t *testing.T) {
	bt, err := readBootTime()
	require.NoError(t, err)
	assert.True(t, bt.Before(time.Now()))
	assert.True(t, bt.After(time.Unix(1_000_000_000, 0)))
}

func TestReadShutdownCauseOnDarwin(t *testing.T) {
	_, err := readShutdownCause(context.Background())
	if err != nil {
		t.Skipf("log show gave no cause: %v", err)
	}
}
