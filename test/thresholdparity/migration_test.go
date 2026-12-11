// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package thresholdparity

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/pdata/pmetric"

	"github.com/vladistan/otelcol-custom/processor/thresholdprocessor"
	"github.com/vladistan/otelcol-custom/test/ottlparity"
)

func TestMigrationSnippet_ReadmeFilterMatchesTheReadmeConfig(t *testing.T) {
	raw, err := os.ReadFile("../../processor/thresholdprocessor/README.md")
	require.NoError(t, err)
	snippet, err := ottlparity.MigrationSnippet(string(raw))
	require.NoError(t, err)
	oldP, err := ottlparity.SnippetMetrics(snippet, "filter/process")
	require.NoError(t, err)
	_, config, ok := strings.Cut(string(raw), "Linux process table:\n\n```yaml\n")
	require.True(t, ok)
	config, _, _ = strings.Cut(config, "```")
	f := thresholdprocessor.NewFactory()
	cfg, err := ottlparity.SnippetConfig(f, config, "threshold/process")
	require.NoError(t, err)

	diffs, err := ottlparity.CompareMetrics(context.Background(), oldP, ottlparity.ComponentMetrics(f, cfg), capture(false))

	require.NoError(t, err)
	ottlparity.Check(t, diffs, nil)
}

func TestThreshold_MetricWithoutARowIsUnchanged(t *testing.T) {
	same := func(_ context.Context, in pmetric.Metrics) (pmetric.Metrics, error) { return in, nil }
	comp := ottlparity.ComponentMetrics(thresholdprocessor.NewFactory(), &thresholdprocessor.Config{Thresholds: linuxTable})

	diffs, err := ottlparity.CompareMetrics(context.Background(), same, comp, uptimes())

	require.NoError(t, err)
	ottlparity.Check(t, diffs, nil)
}
