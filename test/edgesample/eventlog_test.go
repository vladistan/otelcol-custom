// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// cspell:ignore edgesample
package edgesample

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/confmap/confmaptest"
)

// The event log receiver rejects a block that sets both keys.
func TestSamples_EventLogReceivers_SetChannelOrQueryNotBoth(t *testing.T) {
	files, err := filepath.Glob("../configs/*.yaml")
	require.NoError(t, err)
	checked := 0

	for _, file := range files {
		conf, err := confmaptest.LoadConf(file)
		require.NoError(t, err, file)
		receivers, _ := conf.ToStringMap()["receivers"].(map[string]any)
		for name, value := range receivers {
			block, ok := value.(map[string]any)
			if !ok || !strings.HasPrefix(name, "windows_event_log") {
				continue
			}
			checked++
			_, channel := block["channel"]
			_, query := block["query"]
			assert.False(t, channel && query, "%s: %s sets channel and query", file, name)
		}
	}

	assert.Positive(t, checked)
}
