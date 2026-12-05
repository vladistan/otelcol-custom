// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package googlecloudlogentryencodingextension

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/confmap/confmaptest"

	"github.com/open-telemetry/opentelemetry-collector-contrib/extension/encoding/googlecloudlogentryencodingextension/internal/metadata"
)

const flowEntry = `{"insertId":"id-1","jsonPayload":{"connection":{"protocol":6,"src_ip":"192.0.2.10","dest_ip":"198.51.100.20","src_port":44321,"dest_port":443},"reporter":"SRC","src_gke_details":{"cluster":{"cluster_name":"example-cluster","cluster_location":"example-region1"},"pod":{"pod_name":"pod-a","pod_namespace":"example-ns","pod_workload":{"workload_name":"example-app","workload_type":"Deployment"}}}},"resource":{"type":"gce_subnetwork","labels":{"project_id":"example-project","location":"example-region1","subnetwork_name":"example-subnet"}},"timestamp":"2026-11-29T03:10:00Z","logName":"projects/example-project/logs/compute.googleapis.com%2Fvpc_flows"}`

func TestVPCFlowExtraFields_Config(t *testing.T) {
	t.Parallel()

	cm, err := confmaptest.LoadConf(filepath.Join("testdata", "config.yaml"))
	require.NoError(t, err)

	cfg := createDefaultConfig()
	sub, err := cm.Sub(component.NewIDWithName(metadata.Type, "vpcflow_extra_fields").String())
	require.NoError(t, err)
	require.NoError(t, sub.Unmarshal(cfg))
	require.True(t, cfg.(*Config).VPCFlowExtraFields)
	require.False(t, createDefaultConfig().(*Config).VPCFlowExtraFields)
}

func TestVPCFlowExtraFields_OffGivesTheUpstreamRecord(t *testing.T) {
	t.Parallel()

	logs, err := newTestExtension(t, *createDefaultConfig().(*Config)).UnmarshalLogs([]byte(flowEntry))
	require.NoError(t, err)

	res := logs.ResourceLogs().At(0).Resource().Attributes().AsRaw()
	require.NotContains(t, res, "cloud.provider")
	rec := logs.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(0).Attributes().AsRaw()
	require.NotContains(t, rec, "gcp.vpc.flow.protocol")
	require.NotContains(t, rec, "gcp.vpc.flow.source.gke.pod.name")
	require.Equal(t, "tcp", rec["network.transport"])
}

func TestVPCFlowExtraFields_OnAddsProviderProtocolAndGKE(t *testing.T) {
	t.Parallel()

	cfg := createDefaultConfig().(*Config)
	cfg.VPCFlowExtraFields = true
	logs, err := newTestExtension(t, *cfg).UnmarshalLogs([]byte(flowEntry))
	require.NoError(t, err)

	res := logs.ResourceLogs().At(0).Resource().Attributes().AsRaw()
	require.Equal(t, "gcp", res["cloud.provider"])
	require.Equal(t, "example-project", res["gcp.label.project_id"])
	require.Equal(t, "example-region1", res["gcp.label.location"])
	require.Equal(t, "example-subnet", res["gcp.label.subnetwork_name"])

	rec := logs.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(0).Attributes().AsRaw()
	require.Equal(t, int64(6), rec["gcp.vpc.flow.protocol"])
	require.Equal(t, "example-cluster", rec["gcp.vpc.flow.source.gke.cluster.name"])
	require.Equal(t, "pod-a", rec["gcp.vpc.flow.source.gke.pod.name"])
	require.Equal(t, "example-ns", rec["gcp.vpc.flow.source.gke.pod.namespace"])
	require.Equal(t, "example-app", rec["gcp.vpc.flow.source.gke.pod.workload.name"])
}

func TestVPCFlowExtraFields_OtherLogTypesGetNoProvider(t *testing.T) {
	t.Parallel()

	cfg := createDefaultConfig().(*Config)
	cfg.VPCFlowExtraFields = true
	entry := `{"insertId":"id-2","textPayload":"x","timestamp":"2026-11-29T03:10:00Z","logName":"projects/example-project/logs/other"}`
	logs, err := newTestExtension(t, *cfg).UnmarshalLogs([]byte(entry))
	require.NoError(t, err)
	require.NotContains(t, logs.ResourceLogs().At(0).Resource().Attributes().AsRaw(), "cloud.provider")
}
