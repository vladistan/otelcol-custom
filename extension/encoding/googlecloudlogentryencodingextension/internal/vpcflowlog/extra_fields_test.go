// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package vpcflowlog

import (
	"testing"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/pdata/pcommon"
)

const payloadWithGKE = `{
  "connection": {"protocol": 6, "src_ip": "192.0.2.10", "dest_ip": "198.51.100.20", "src_port": 44321, "dest_port": 443},
  "reporter": "SRC",
  "bytes_sent": "4200",
  "packets_sent": "10",
  "start_time": "2026-11-29T03:00:00Z",
  "end_time": "2026-11-29T03:10:00Z",
  "src_gke_details": {
    "cluster": {"cluster_name": "example-cluster", "cluster_location": "example-region1"},
    "pod": {
      "pod_name": "pod-a", "pod_namespace": "example-ns",
      "pod_workload": {"workload_name": "example-app", "workload_type": "Deployment"}
    },
    "service": [
      {"service_name": "example-svc", "service_namespace": "example-ns"},
      {"service_name": "second-svc", "service_namespace": "other-ns"}
    ]
  },
  "dest_gke_details": {
    "cluster": {"cluster_name": "example-cluster", "cluster_location": "example-region1"},
    "pod": {"pod_name": "pod-b", "pod_namespace": "other-ns"},
    "service": {"service_name": "object-svc", "service_namespace": "other-ns"}
  }
}`

func parseExtra(t *testing.T, payload string, extra bool) map[string]any {
	t.Helper()
	attrs := pcommon.NewMap()
	require.NoError(t, ParsePayloadIntoAttributesExtra([]byte(payload), attrs, extra))
	return attrs.AsRaw()
}

func TestExtraFields_OffKeepsTheDefaultOutput(t *testing.T) {
	t.Parallel()

	got := parseExtra(t, payloadWithGKE, false)
	for k := range got {
		require.NotContains(t, k, ".gke.", "GKE attribute %q must not be written when the option is off", k)
	}
	require.NotContains(t, got, "gcp.vpc.flow.protocol")
	require.Equal(t, "tcp", got["network.transport"])

	// the exported function without the flag gives the same result
	attrs := pcommon.NewMap()
	require.NoError(t, ParsePayloadIntoAttributes([]byte(payloadWithGKE), attrs))
	require.Equal(t, got, attrs.AsRaw())
}

func TestExtraFields_OnAddsProtocolNumberAndGKEDetails(t *testing.T) {
	t.Parallel()

	got := parseExtra(t, payloadWithGKE, true)

	want := map[string]any{
		"gcp.vpc.flow.protocol": int64(6),

		"gcp.vpc.flow.source.gke.cluster.name":           "example-cluster",
		"gcp.vpc.flow.source.gke.cluster.location":       "example-region1",
		"gcp.vpc.flow.source.gke.pod.name":               "pod-a",
		"gcp.vpc.flow.source.gke.pod.namespace":          "example-ns",
		"gcp.vpc.flow.source.gke.pod.workload.name":      "example-app",
		"gcp.vpc.flow.source.gke.pod.workload.type":      "Deployment",
		"gcp.vpc.flow.source.gke.service.name":           "example-svc",
		"gcp.vpc.flow.source.gke.service.namespace":      "example-ns",
		"gcp.vpc.flow.destination.gke.cluster.name":      "example-cluster",
		"gcp.vpc.flow.destination.gke.cluster.location":  "example-region1",
		"gcp.vpc.flow.destination.gke.pod.name":          "pod-b",
		"gcp.vpc.flow.destination.gke.pod.namespace":     "other-ns",
		"gcp.vpc.flow.destination.gke.service.name":      "object-svc",
		"gcp.vpc.flow.destination.gke.service.namespace": "other-ns",
	}
	for k, v := range want {
		require.Equal(t, v, got[k], k)
	}
	// the second service of a list is not written, and a missing workload leaves no attribute
	require.NotContains(t, got, "gcp.vpc.flow.destination.gke.pod.workload.name")
	require.NotContains(t, got, "gcp.vpc.flow.destination.gke.pod.workload.type")
	// the existing attributes stay
	require.Equal(t, "192.0.2.10", got["source.address"])
	require.Equal(t, "tcp", got["network.transport"])
	require.Equal(t, "SRC", got["gcp.vpc.flow.reporter"])
}

func TestExtraFields_ProtocolNumberForEveryProtocol(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		payload string
		want    any
		absent  bool
	}{
		{name: "tcp", payload: `{"connection":{"protocol":6,"src_ip":"192.0.2.1","dest_ip":"192.0.2.2"}}`, want: int64(6)},
		{name: "udp", payload: `{"connection":{"protocol":17,"src_ip":"192.0.2.1","dest_ip":"192.0.2.2"}}`, want: int64(17)},
		{name: "icmp", payload: `{"connection":{"protocol":1,"src_ip":"192.0.2.1","dest_ip":"192.0.2.2"}}`, want: int64(1)},
		{name: "a number with no name keeps the number", payload: `{"connection":{"protocol":250,"src_ip":"192.0.2.1","dest_ip":"192.0.2.2"}}`, want: int64(250)},
		{name: "no protocol", payload: `{"connection":{"src_ip":"192.0.2.1","dest_ip":"192.0.2.2"}}`, absent: true},
		{name: "no connection", payload: `{"reporter":"DEST"}`, absent: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := parseExtra(t, tt.payload, true)
			if tt.absent {
				require.NotContains(t, got, "gcp.vpc.flow.protocol")
				return
			}
			require.Equal(t, tt.want, got["gcp.vpc.flow.protocol"])
		})
	}
}

func TestExtraFields_GKEDetailsCanBePartial(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		payload string
		want    map[string]any
		absent  []string
	}{
		{
			name:    "cluster only",
			payload: `{"dest_gke_details":{"cluster":{"cluster_name":"example-cluster"}}}`,
			want:    map[string]any{"gcp.vpc.flow.destination.gke.cluster.name": "example-cluster"},
			absent: []string{
				"gcp.vpc.flow.destination.gke.cluster.location",
				"gcp.vpc.flow.destination.gke.pod.name",
				"gcp.vpc.flow.destination.gke.service.name",
			},
		},
		{
			name:    "empty details write nothing",
			payload: `{"src_gke_details":{}}`,
			absent:  []string{"gcp.vpc.flow.source.gke.cluster.name", "gcp.vpc.flow.source.gke.pod.name"},
		},
		{
			name:    "empty service list writes nothing",
			payload: `{"src_gke_details":{"service":[]}}`,
			absent:  []string{"gcp.vpc.flow.source.gke.service.name", "gcp.vpc.flow.source.gke.service.namespace"},
		},
		{
			name:    "no details",
			payload: `{"reporter":"SRC"}`,
			absent:  []string{"gcp.vpc.flow.source.gke.cluster.name", "gcp.vpc.flow.destination.gke.cluster.name"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := parseExtra(t, tt.payload, true)
			for k, v := range tt.want {
				require.Equal(t, v, got[k], k)
			}
			for _, k := range tt.absent {
				require.NotContains(t, got, k)
			}
		})
	}
}

func TestExtraFields_BadJSONInGKEDetailsIsAnError(t *testing.T) {
	t.Parallel()

	attrs := pcommon.NewMap()
	err := ParsePayloadIntoAttributesExtra([]byte(`{"src_gke_details":{"service":7}}`), attrs, true)
	require.Error(t, err)
}

func TestExtraFields_OffIgnoresMalformedGKEDetails(t *testing.T) {
	t.Parallel()

	attrs := pcommon.NewMap()
	err := ParsePayloadIntoAttributesExtra([]byte(`{"connection":{"protocol":6,"src_ip":"192.0.2.1"},"src_gke_details":{"service":7}}`), attrs, false)
	require.NoError(t, err)
	require.Equal(t, "192.0.2.1", attrs.AsRaw()["source.address"])
}
