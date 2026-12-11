// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// cspell:ignore macos

package macoslogstreamreceiver

import (
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/receiver/receivertest"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/metric/noop"
)

const operatorDoc = "../../docs/macos-edge.md"

func TestDocs_ListTheReceiverAndEveryOption(t *testing.T) {
	section := unifiedLogSection(t)
	assert.Contains(t, section, "`"+NewFactory().Type().String()+"` receiver")

	fields := reflect.VisibleFields(reflect.TypeFor[Config]())
	require.NotEmpty(t, fields)
	for _, field := range fields {
		name, _, _ := strings.Cut(field.Tag.Get("mapstructure"), ",")
		require.NotEmpty(t, name, "Config.%s has no mapstructure name", field.Name)
		assert.Contains(t, section, "\n| `"+name+"` |", "no option row for %s in %s", name, operatorDoc)
	}
}

func TestDocs_ListEveryCounter(t *testing.T) {
	section := unifiedLogSection(t)
	var names []string
	settings := receivertest.NewNopSettings(NewFactory().Type())
	settings.MeterProvider = namingProvider{names: &names}
	_, err := newReceiver(settings, NewFactory().CreateDefaultConfig().(*Config), nil, nil, systemClock{})
	require.NoError(t, err)

	// An instrument of another kind would escape the recording meter.
	held := reflect.VisibleFields(reflect.TypeFor[counters]())
	for _, field := range held {
		require.Equal(t, reflect.TypeFor[metric.Int64Counter](), field.Type, "counters.%s", field.Name)
	}
	require.NotEmpty(t, names)
	require.Len(t, names, len(held))
	for _, name := range names {
		assert.Contains(t, section, "\n| `"+name+"` |", "no counter row for %s in %s", name, operatorDoc)
	}
}

func TestDocs_StateThatARecordLogShowOmitsIsLostWithoutAWarning(t *testing.T) {
	assert.Contains(t, unifiedLogSection(t), "\nKnown limit: the backfill cannot recover a record that `log show` does not return, and the receiver gives no warning for it.\n")
}

// unifiedLogSection is the part of the operator document about this receiver.
func unifiedLogSection(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(operatorDoc)
	require.NoError(t, err)
	_, rest, found := strings.Cut(string(raw), "\n## Unified log\n")
	require.True(t, found, "%s has no Unified log section", operatorDoc)
	section, _, _ := strings.Cut(rest, "\n## ")
	return section
}

// namingProvider records the name of each Int64Counter the receiver creates.
type namingProvider struct {
	noop.MeterProvider
	names *[]string
}

func (p namingProvider) Meter(string, ...metric.MeterOption) metric.Meter {
	return namingMeter{names: p.names}
}

type namingMeter struct {
	noop.Meter
	names *[]string
}

func (m namingMeter) Int64Counter(name string, _ ...metric.Int64CounterOption) (metric.Int64Counter, error) {
	*m.names = append(*m.names, name)
	return noop.Int64Counter{}, nil
}
