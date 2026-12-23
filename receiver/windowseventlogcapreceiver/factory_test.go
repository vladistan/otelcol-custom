// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package windowseventlogcapreceiver

import (
	"testing"

	"github.com/open-telemetry/opentelemetry-collector-contrib/receiver/windowseventlogreceiver"
)

func TestFactoryKeepsTypeAndConfig(t *testing.T) {
	f := NewFactory()
	if got := f.Type().String(); got != "windows_event_log" {
		t.Errorf("type = %q, want windows_event_log", got)
	}
	if got := windowseventlogreceiver.NewFactory().Type(); got != f.Type() {
		t.Errorf("type = %q, upstream has %q", f.Type(), got)
	}
	if _, ok := f.CreateDefaultConfig().(*Config); !ok {
		t.Errorf("default config is %T, want *Config", f.CreateDefaultConfig())
	}
}
