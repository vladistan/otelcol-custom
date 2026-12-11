// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

//go:build darwin && cgo

package macthermalreceiver

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.opentelemetry.io/collector/receiver/receivertest"
)

func openOrSkip(t *testing.T) *ioKitSMC {
	t.Helper()
	source, err := openIOKitSMC()
	if err != nil {
		t.Skipf("the SMC cannot be opened here: %v", err)
	}
	t.Cleanup(func() { assert.NoError(t, source.Close()) })
	return source.(*ioKitSMC)
}

func TestIOKitSMC_ReadsTheKeyCountAndReportsAMissingKey(t *testing.T) {
	smc := openOrSkip(t)

	count, err := smc.Read("#KEY")
	require.NoError(t, err)
	assert.Equal(t, "ui32", count.Type)
	assert.Len(t, count.Bytes, 4)

	_, err = smc.Read("ZZZZ")
	assert.ErrorIs(t, err, errKeyMissing)
	_, err = smc.Read("abc")
	assert.Error(t, err)
}

// TestIOKitSMC_ListsTheKeys prints the key table of this model when MACTHERMAL_LIST_KEYS is set.
func TestIOKitSMC_ListsTheKeys(t *testing.T) {
	if os.Getenv("MACTHERMAL_LIST_KEYS") == "" {
		t.Skip("set MACTHERMAL_LIST_KEYS=1 to print the key table")
	}
	smc := openOrSkip(t)
	count, err := smc.Read("#KEY")
	require.NoError(t, err)
	total := uint32(count.Bytes[0])<<24 | uint32(count.Bytes[1])<<16 | uint32(count.Bytes[2])<<8 | uint32(count.Bytes[3])
	for index := uint32(0); index < total; index++ {
		key, err := smc.keyAt(index)
		require.NoError(t, err)
		value, err := smc.Read(key)
		if err != nil {
			fmt.Printf("KEY %s error %v\n", key, err)
			continue
		}
		fmt.Printf("KEY %s %q %d\n", key, value.Type, len(value.Bytes))
	}
}

// TestRealScrape_RunsWithoutAnErrorOrAPanic reads this Mac and checks only what holds on any model.
func TestRealScrape_RunsWithoutAnErrorOrAPanic(t *testing.T) {
	openOrSkip(t)
	settings := receivertest.NewNopSettings(NewFactory().Type())
	receiver, err := newReceiver(settings, NewFactory().CreateDefaultConfig().(*Config), consumertest.NewNop(), openIOKitSMC, readSysctl)
	require.NoError(t, err)

	md := receiver.scrape(time.Now())

	assert.Equal(t, 1, md.ResourceMetrics().Len())
	require.NoError(t, receiver.Shutdown(context.Background()))
}
