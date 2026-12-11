// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// cspell:ignore macos macosunified
package macoslogstreamreceiver

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The fixture of the macosunified branch tests holds INVENTED lines; each must pass through as it is.
func TestStream_TheMacosUnifiedFixturesKeepTheirShape(t *testing.T) {
	raw, err := os.ReadFile("../../test/macosdiag/testdata/invented-unified.ndjson")
	require.NoError(t, err)
	lines := strings.Split(strings.TrimRight(string(raw), "\n"), "\n")
	fx := newFixture(t, nil)
	fx.start(t)

	fx.log.next(t).write(t, lines...)

	for i, record := range fx.waitRecords(t, len(lines)) {
		assert.Equal(t, lines[i], record.Body().Str())
		assert.Equal(t, map[string]any{"log.source": "macos.unified"}, record.Attributes().AsRaw())
		assert.False(t, record.Timestamp().AsTime().IsZero())
	}
}
