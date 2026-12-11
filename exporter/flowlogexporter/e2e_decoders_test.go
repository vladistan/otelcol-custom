// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package flowlogexporter

import (
	"context"
	"testing"
	"time"

	"github.com/open-telemetry/opentelemetry-collector-contrib/extension/encoding/awslogsencodingextension"
	"github.com/open-telemetry/opentelemetry-collector-contrib/extension/encoding/googlecloudlogentryencodingextension"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/confmap"
	"go.opentelemetry.io/collector/extension"
	"go.opentelemetry.io/collector/extension/extensiontest"
	"go.opentelemetry.io/collector/pdata/plog"
)

// logsDecoder is what both encoding extensions implement.
type logsDecoder interface {
	UnmarshalLogs(buf []byte) (plog.Logs, error)
}

func decoderFor(t *testing.T, f extension.Factory, block map[string]any) logsDecoder {
	t.Helper()
	cfg := f.CreateDefaultConfig()
	require.NoError(t, confmap.NewFromStringMap(block).Unmarshal(cfg))
	ext, err := f.Create(context.Background(), extensiontest.NewNopSettings(f.Type()), cfg)
	require.NoError(t, err)
	require.NoError(t, ext.Start(context.Background(), componenttest.NewNopHost()))
	dec, ok := ext.(logsDecoder)
	require.True(t, ok, "%s does not decode logs", f.Type())
	return dec
}

// withS3Attrs adds the object attributes the receiver writes to every resource.
func withS3Attrs(ld plog.Logs, key string) {
	for i := range ld.ResourceLogs().Len() {
		a := ld.ResourceLogs().At(i).Resource().Attributes()
		a.PutStr("aws.s3.bucket", fixtureBucket)
		a.PutStr("aws.s3.key", key)
		a.PutStr("aws.s3.last_modified", fixtureModified.Format(time.RFC3339))
	}
}

const awsExtendedHeader = "version account-id interface-id srcaddr dstaddr srcport dstport protocol packets bytes start end action log-status vpc-id subnet-id instance-id tcp-flags type pkt-srcaddr pkt-dstaddr region az-id flow-direction traffic-path\n"

func TestE2E_AWSDecoderToExporter(t *testing.T) {
	dec := decoderFor(t, awslogsencodingextension.NewFactory(), map[string]any{
		"format":  "vpcflow",
		"vpcflow": map[string]any{"file_format": "plain-text", "raw_fields": true},
	})
	input := awsExtendedHeader +
		"5 111122223333 eni-0example0001 192.0.2.10 198.51.100.20 443 51234 6 10 4096 1795921200 1795921800 ACCEPT OK vpc-0example0001 subnet-0example0001 i-0example0001 19 IPv4 203.0.113.5 198.51.100.20 eu-example-1 euw1-az1 ingress 1\n" +
		"5 111122223333 eni-0example0002 - - - - - - - 1795921200 1795921800 - NODATA - - - - - - - - - - -\n"
	logs, err := dec.UnmarshalLogs([]byte(input))
	require.NoError(t, err)
	withS3Attrs(logs, fixtureKey)

	fake := &fakeConn{}
	r := started(t, cloudConfig(), fake)
	require.NoError(t, r.e.pushLogs(context.Background(), logs))

	batches := fake.batchList()
	require.Len(t, batches, 1)
	b := batches[0]
	require.Len(t, b.rows, 2)
	assert.Equal(t, "192.0.2.10", valueOf(b, "srcaddr", 0))
	assert.Equal(t, "198.51.100.20", valueOf(b, "dstaddr", 0))
	assert.Equal(t, "203.0.113.5", valueOf(b, "pkt_srcaddr", 0))
	assert.EqualValues(t, 6, valueOf(b, "protocol", 0))
	assert.Equal(t, "111122223333", valueOf(b, "account_id", 0))
	assert.Equal(t, "", valueOf(b, "srcaddr", 1))
	assert.Equal(t, "NODATA", valueOf(b, "log_status", 1))
	for _, col := range wantNameColumns {
		assert.NotContains(t, columnsOf(b.query), col)
	}
	assert.Equal(t, map[string]int64{"": 2}, r.counter("otelcol_flowlog_rows_inserted"))
}

func TestE2E_GCPDecoderToExporter(t *testing.T) {
	dec := decoderFor(t, googlecloudlogentryencodingextension.NewFactory(), map[string]any{"vpcflow_extra_fields": true})
	entry := `{"insertId":"uid-0001","jsonPayload":{"connection":{"protocol":6,"src_ip":"192.0.2.30","dest_ip":"198.51.100.40","src_port":34000,"dest_port":8080},"reporter":"SRC","bytes_sent":"1000","packets_sent":"7","start_time":"2026-11-29T03:00:00Z","end_time":"2026-11-29T03:10:00Z","src_gke_details":{"cluster":{"cluster_name":"example-cluster","cluster_location":"example-region1"},"pod":{"pod_name":"pod-a","pod_namespace":"ns-a","pod_workload":{"workload_name":"workload-a","workload_type":"Deployment"}}},"dest_gke_details":{"cluster":{"cluster_name":"example-cluster"},"pod":{"pod_name":"pod-b","pod_namespace":"ns-b"}}},"resource":{"type":"gce_subnetwork","labels":{"project_id":"example-project","location":"example-region-1","subnetwork_name":"example-subnet"}},"timestamp":"2026-11-29T03:10:00Z","logName":"projects/example-project/logs/compute.googleapis.com%2F` + `vpc_flows"}`
	logs, err := dec.UnmarshalLogs([]byte(entry))
	require.NoError(t, err)
	withS3Attrs(logs, "vpcflowlogs/gcp/vpc_flows/2026/11/29/part-0001.json")

	fake := &fakeConn{}
	r := started(t, cloudConfig(), fake)
	require.NoError(t, r.e.pushLogs(context.Background(), logs))

	batches := fake.batchList()
	require.Len(t, batches, 1)
	b := batches[0]
	require.Len(t, b.rows, 1)
	assert.Equal(t, "192.0.2.30", valueOf(b, "srcaddr", 0))
	assert.Equal(t, "198.51.100.40", valueOf(b, "dstaddr", 0))
	assert.EqualValues(t, 6, valueOf(b, "protocol", 0))
	assert.Equal(t, "example-project", valueOf(b, "account_id", 0))
	assert.Equal(t, "egress", valueOf(b, "flow_direction", 0))
	assert.Equal(t, "example-cluster", valueOf(b, "src_k8s_cluster", 0))
	assert.Equal(t, "pod-a", valueOf(b, "src_k8s_pod", 0))
	assert.Equal(t, "ns-a", valueOf(b, "src_k8s_namespace", 0))
	assert.Equal(t, "workload-a", valueOf(b, "src_k8s_workload", 0))
	assert.Equal(t, "pod-b", valueOf(b, "dst_k8s_pod", 0))
	assert.Equal(t, map[string]int64{"": 1}, r.counter("otelcol_flowlog_rows_inserted"))
}
