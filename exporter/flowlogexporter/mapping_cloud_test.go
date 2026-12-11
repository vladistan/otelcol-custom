// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package flowlogexporter

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	wantSourceFile = fixtureBucket + "/" + fixtureKey
	wantStart      = fixtureStart
	wantEnd        = fixtureEnd
)

func TestCloudMap_AWSFullRecord_FillsTheColumnsOfTheLoader(t *testing.T) {
	res := mapCloudOne(t, cloudConfig(), awsResource(nil), awsRecord(nil))

	require.True(t, res.ok)
	assert.Equal(t, row{
		"cloud": "aws", "account_id": "111122223333", "region": "eu-example-1", "source_file": wantSourceFile,
		"loader": "flowlog-cloud", "collector": "gateway-0", "flow_type": "aws_vpc_flow", "version": int32(5),
		"interface_id": "eni-0example0001", "vpc_id": "vpc-0example0001", "subnet_id": "subnet-0example0001",
		"instance_id": "i-0example0001", "srcaddr": "192.0.2.10", "dstaddr": "198.51.100.20",
		"pkt_srcaddr": "203.0.113.5", "pkt_dstaddr": "198.51.100.20", "srcport": int32(443), "dstport": int32(51234),
		"protocol": int32(6), "packets": int64(10), "bytes": int64(4096), "tcp_flags": int32(19), "type": "IPv4",
		"flow_direction": "ingress", "traffic_path": "1", "action": "ACCEPT", "log_status": "OK", "ip_version": uint8(4),
		"start_time": wantStart, "end_time": wantEnd, "received_at": fixtureModified,
	}, res.row)
	assert.Empty(t, res.warnings)
}

func TestCloudMap_AWSDefaultFormat_LeavesOutTheFieldsTheFormatLacks(t *testing.T) {
	res := mapCloudOne(t, cloudConfig(), awsResource(nil), awsDefaultRecord())

	require.True(t, res.ok)
	assert.Equal(t, row{
		"cloud": "aws", "account_id": "111122223333", "region": "eu-example-1", "source_file": wantSourceFile,
		"loader": "flowlog-cloud", "collector": "gateway-0", "flow_type": "aws_vpc_flow", "version": int32(2),
		"interface_id": "eni-0example0002", "srcaddr": "192.0.2.11", "dstaddr": "198.51.100.21",
		"srcport": int32(53), "dstport": int32(40000), "protocol": int32(17), "packets": int64(2), "bytes": int64(200),
		"action": "ACCEPT", "log_status": "OK", "ip_version": uint8(4),
		"start_time": wantStart, "end_time": wantEnd, "received_at": fixtureModified,
	}, res.row)
	for _, col := range []string{"pkt_srcaddr", "pkt_dstaddr", "vpc_id", "subnet_id", "instance_id", "tcp_flags", "type", "flow_direction", "traffic_path"} {
		assert.NotContains(t, res.row, col, col)
	}
}

func TestCloudMap_AWSNoDataAndSkipData_AreWrittenWithEmptyAddresses(t *testing.T) {
	for _, status := range []string{"NODATA", "SKIPDATA"} {
		res := mapCloudOne(t, cloudConfig(), awsResource(nil), awsNoData(status))

		require.True(t, res.ok, status)
		assert.Equal(t, "", res.row["srcaddr"], status)
		assert.Equal(t, "", res.row["dstaddr"], status)
		assert.Equal(t, status, res.row["log_status"])
		assert.Equal(t, "", res.row["action"], status)
		assert.Equal(t, int64(0), res.row["packets"], status)
		assert.Equal(t, int64(0), res.row["bytes"], status)
		assert.Equal(t, int32(0), res.row["protocol"], status)
		assert.Equal(t, wantStart, res.row["start_time"], status)
		assert.Equal(t, wantEnd, res.row["end_time"], status)
		assert.NotContains(t, res.row, "ip_version", "no address and no type, so no version: "+status)
		assert.Empty(t, res.warnings, status)
	}
}

func TestCloudMap_AWSDashFields_AreLeftOutOfTheRow(t *testing.T) {
	res := mapCloudOne(t, cloudConfig(), awsResource(nil), awsRecord(map[string]any{"network.tcp.flags": nil, "aws.vpc.flow.traffic_path": nil, "host.id": nil}))

	require.True(t, res.ok)
	for _, col := range []string{"tcp_flags", "traffic_path", "instance_id"} {
		assert.NotContains(t, res.row, col, col)
	}
}

func TestCloudMap_AWSAddresses_AreTheRawFieldsOfTheLog(t *testing.T) {
	cases := map[string]map[string]any{
		"NAT on the source side":      {"aws.vpc.flow.srcaddr": "192.0.2.10", "aws.vpc.flow.pkt_srcaddr": "203.0.113.5", "aws.vpc.flow.dstaddr": "198.51.100.20", "aws.vpc.flow.pkt_dstaddr": "198.51.100.20"},
		"NAT on the destination side": {"aws.vpc.flow.srcaddr": "192.0.2.10", "aws.vpc.flow.pkt_srcaddr": "192.0.2.10", "aws.vpc.flow.dstaddr": "198.51.100.20", "aws.vpc.flow.pkt_dstaddr": "203.0.113.7"},
		"no NAT":                      {"aws.vpc.flow.srcaddr": "192.0.2.10", "aws.vpc.flow.pkt_srcaddr": "192.0.2.10", "aws.vpc.flow.dstaddr": "198.51.100.20", "aws.vpc.flow.pkt_dstaddr": "198.51.100.20"},
	}
	for name, over := range cases {
		res := mapCloudOne(t, cloudConfig(), awsResource(nil), awsRecord(over))

		require.True(t, res.ok, name)
		for attr, col := range map[string]string{"aws.vpc.flow.srcaddr": "srcaddr", "aws.vpc.flow.dstaddr": "dstaddr", "aws.vpc.flow.pkt_srcaddr": "pkt_srcaddr", "aws.vpc.flow.pkt_dstaddr": "pkt_dstaddr"} {
			assert.Equal(t, over[attr], res.row[col], name+" "+col)
		}
	}
}

func TestCloudMap_AWSTypeAndDirection_AreRestoredToTheLoaderValues(t *testing.T) {
	for in, want := range map[string]string{"ipv4": "IPv4", "ipv6": "IPv6", "efa": "EFA", "efa-only": "EFA-only", "other": "other"} {
		assert.Equal(t, want, mapCloudOne(t, cloudConfig(), awsResource(nil), awsRecord(map[string]any{"network.type": in})).row["type"], in)
	}
	for in, want := range map[string]string{"receive": "ingress", "transmit": "egress", "odd": "odd"} {
		assert.Equal(t, want, mapCloudOne(t, cloudConfig(), awsResource(nil), awsRecord(map[string]any{"network.io.direction": in})).row["flow_direction"], in)
	}
}

func TestCloudMap_AWSIPVersion_ComesFromTheTypeThenFromAColonInTheAddress(t *testing.T) {
	v6 := awsRecord(map[string]any{"network.type": "ipv6", "aws.vpc.flow.srcaddr": "2001:db8::1", "aws.vpc.flow.dstaddr": "2001:db8::2", "aws.vpc.flow.pkt_srcaddr": nil, "aws.vpc.flow.pkt_dstaddr": nil})
	assert.Equal(t, uint8(6), mapCloudOne(t, cloudConfig(), awsResource(nil), v6).row["ip_version"])

	byAddress := awsRecord(map[string]any{"network.type": nil, "aws.vpc.flow.srcaddr": "2001:db8::1", "aws.vpc.flow.dstaddr": "2001:db8::2"})
	assert.Equal(t, uint8(6), mapCloudOne(t, cloudConfig(), awsResource(nil), byAddress).row["ip_version"])
	assert.NotContains(t, mapCloudOne(t, cloudConfig(), awsResource(nil), byAddress).row, "type")
}

func TestCloudMap_AWSRegion_ComesFromTheKeyThenTheResource(t *testing.T) {
	noRegionKey := awsResource(map[string]any{"aws.s3.key": "AWSLogs/year=2026/example.log.parquet", "cloud.region": "eu-example-2"})
	assert.Equal(t, "eu-example-2", mapCloudOne(t, cloudConfig(), noRegionKey, awsRecord(nil)).row["region"])

	none := awsResource(map[string]any{"aws.s3.key": "AWSLogs/year=2026/example.log.parquet"})
	assert.Equal(t, "", mapCloudOne(t, cloudConfig(), none, awsRecord(nil)).row["region"])
}

func TestCloudMap_AWSStart_AcceptsSecondsAndTheISOForm(t *testing.T) {
	iso := awsRecord(map[string]any{"aws.vpc.flow.start": fixtureStart.Format(time.RFC3339Nano)})
	res := mapCloudOne(t, cloudConfig(), awsResource(nil), iso)

	require.True(t, res.ok)
	assert.Equal(t, wantStart, res.row["start_time"])
}

func TestCloudMap_ProvenanceMissing_GivesAnEmptySourceFileAndTheObservedTimeForReceivedAt(t *testing.T) {
	res := mapCloudOne(t, cloudConfig(), awsResource(map[string]any{"aws.s3.bucket": nil, "aws.s3.key": nil, "aws.s3.last_modified": nil}), awsRecord(nil))

	require.True(t, res.ok)
	assert.Equal(t, "", res.row["source_file"])
	assert.False(t, res.row["received_at"].(time.Time).IsZero())
}

func TestCloudMap_AWSKeyWithoutABucket_IsTheSourceFileAlone(t *testing.T) {
	res := mapCloudOne(t, cloudConfig(), awsResource(map[string]any{"aws.s3.bucket": nil}), awsRecord(nil))

	assert.Equal(t, fixtureKey, res.row["source_file"])
}

func TestCloudMap_AWSUnmappable_IsNotMapped(t *testing.T) {
	cases := map[string]map[string]any{
		"OK record without a source address":      {"aws.vpc.flow.srcaddr": nil, "aws.vpc.flow.pkt_srcaddr": nil},
		"OK record without a destination address": {"aws.vpc.flow.dstaddr": nil, "aws.vpc.flow.pkt_dstaddr": nil},
		"address that is not an address":          {"aws.vpc.flow.srcaddr": "not an address"},
		"no status and no address":                {"aws.vpc.flow.status": nil, "aws.vpc.flow.srcaddr": nil, "aws.vpc.flow.dstaddr": nil},
		"zero start":                              {"aws.vpc.flow.start": int64(0)},
		"start after 2100":                        {"aws.vpc.flow.start": int64(5000000000000)},
		"no start":                                {"aws.vpc.flow.start": nil},
		"start that is not a time":                {"aws.vpc.flow.start": "yesterday"},
	}
	for name, over := range cases {
		assert.False(t, mapCloudOne(t, cloudConfig(), awsResource(nil), awsRecord(over)).ok, name)
	}
}

func TestCloudMap_AWSRecordWithoutAnEndTime_IsNotMapped(t *testing.T) {
	ld := cloudLogs(cloudBatch{resource: awsResource(nil), records: []map[string]any{awsRecord(nil)}})
	rl := ld.ResourceLogs().At(0)
	rec := rl.ScopeLogs().At(0).LogRecords().At(0)
	rec.SetTimestamp(0)
	m := newMapper(cloudConfig(), "gateway-0", func(string) {}, func(string) {})

	_, ok := m.mapCloud(rl.Resource(), rec)

	assert.False(t, ok)
}

func TestCloudMap_GCPFullRecord_FillsTheColumnsOfTheLoaderAndTheNameColumns(t *testing.T) {
	res := mapCloudOne(t, cloudConfig(), gcpResource(nil), gcpRecord(nil))

	require.True(t, res.ok)
	assert.Equal(t, row{
		"cloud": "gcp", "account_id": "example-project", "region": "example-region-1", "subnet_id": "example-subnet",
		"source_file": fixtureBucket + "/vpcflowlogs/gcp/vpc_flows/2026/11/29/part-0001.json", "insert_id": "uid-0001",
		"loader": "flowlog-cloud", "collector": "gateway-0", "flow_type": "gcp_vpc_flow",
		"srcaddr": "192.0.2.30", "dstaddr": "198.51.100.40", "srcport": int32(34000), "dstport": int32(8080),
		"protocol": int32(6), "packets": int64(7), "bytes": int64(1000), "vpc_id": "example-vpc-a", "peer_vpc_id": "example-vpc-b",
		"flow_direction": "egress", "instance_id": "example-vm-a", "ip_version": uint8(4),
		"src_instance": "example-vm-a", "dst_instance": "example-vm-b",
		"src_k8s_cluster": "example-cluster", "src_k8s_namespace": "ns-a", "src_k8s_pod": "pod-a", "src_k8s_workload": "workload-a",
		"dst_k8s_cluster": "example-cluster", "dst_k8s_namespace": "ns-b", "dst_k8s_pod": "pod-b", "dst_k8s_workload": "workload-b",
		"src_service": "example-service-a", "dst_service": "example-service-b",
		"start_time": wantStart, "end_time": wantEnd, "received_at": fixtureModified,
	}, res.row)
	assert.Empty(t, res.warnings)
}

func TestCloudMap_GCPReporterOnTheDestinationSide_GivesIngressAndTheDestinationInstance(t *testing.T) {
	res := mapCloudOne(t, cloudConfig(), gcpResource(nil), gcpRecord(map[string]any{"gcp.vpc.flow.reporter": "DEST"}))

	assert.Equal(t, "ingress", res.row["flow_direction"])
	assert.Equal(t, "example-vm-b", res.row["instance_id"])
}

func TestCloudMap_GCPNameColumns_AreLeftOutWhenTheDecoderGaveNoValue(t *testing.T) {
	bare := gcpRecord(nil)
	for k := range bare {
		for _, part := range []string{".gke.", ".instance.", ".google_service."} {
			if contains(k, part) {
				delete(bare, k)
			}
		}
	}
	res := mapCloudOne(t, cloudConfig(), gcpResource(nil), bare)

	require.True(t, res.ok)
	for _, col := range wantNameColumns {
		assert.NotContains(t, res.row, col, "a name that is not known is not written as an empty string: "+col)
	}
	assert.NotContains(t, res.row, "instance_id")
}

func TestCloudMap_GCPEmptyValues_AreNotNames(t *testing.T) {
	res := mapCloudOne(t, cloudConfig(), gcpResource(nil), gcpRecord(map[string]any{"gcp.vpc.flow.source.gke.pod.name": "", "gcp.vpc.flow.destination.google_service.name": ""}))

	assert.NotContains(t, res.row, "src_k8s_pod")
	assert.NotContains(t, res.row, "dst_service")
	assert.Contains(t, res.row, "src_k8s_cluster")
}

func TestCloudMap_GCPProtocol_NumberFirstThenName(t *testing.T) {
	byNumber := mapCloudOne(t, cloudConfig(), gcpResource(nil), gcpRecord(map[string]any{"gcp.vpc.flow.protocol": int64(50), "network.transport": "esp"}))
	assert.Equal(t, int32(50), byNumber.row["protocol"])

	byName := mapCloudOne(t, cloudConfig(), gcpResource(nil), gcpRecord(map[string]any{"gcp.vpc.flow.protocol": nil, "network.transport": "udp"}))
	assert.Equal(t, int32(17), byName.row["protocol"])
	assert.Empty(t, byName.warnings)

	unknown := mapCloudOne(t, cloudConfig(), gcpResource(nil), gcpRecord(map[string]any{"gcp.vpc.flow.protocol": nil, "network.transport": "no-such-protocol"}))
	assert.Equal(t, int32(0), unknown.row["protocol"])
	assert.Equal(t, []string{warnUnknownProtocol}, unknown.warnings)
}

func TestCloudMap_GCPUnmappable_IsNotMapped(t *testing.T) {
	cases := map[string]map[string]any{
		"no source address":      {"source.address": nil},
		"no destination address": {"destination.address": nil},
		"not an address":         {"destination.address": "not an address"},
		"no start time":          {"gcp.vpc.flow.start_time": nil},
		"start that is no time":  {"gcp.vpc.flow.start_time": "yesterday"},
		"start before 2000":      {"gcp.vpc.flow.start_time": "1999-12-31T00:00:00Z"},
	}
	for name, over := range cases {
		assert.False(t, mapCloudOne(t, cloudConfig(), gcpResource(nil), gcpRecord(over)).ok, name)
	}
}

func TestCloudMap_GCPEndTime_FallsBackToTheRecordTimestamp(t *testing.T) {
	res := mapCloudOne(t, cloudConfig(), gcpResource(nil), gcpRecord(map[string]any{"gcp.vpc.flow.end_time": nil}))

	require.True(t, res.ok)
	assert.Equal(t, wantEnd, res.row["end_time"])
}

func TestCloudMap_IPv6Addresses_GiveVersionSix(t *testing.T) {
	res := mapCloudOne(t, cloudConfig(), gcpResource(nil), gcpRecord(map[string]any{"source.address": "2001:db8::1", "destination.address": "2001:db8::2"}))

	assert.Equal(t, uint8(6), res.row["ip_version"])
}

func TestCloudMap_EveryFilledColumn_IsATableColumnAndACloudColumn(t *testing.T) {
	ddl := ddlColumns(t)
	for name, res := range map[string]mapResult{
		"aws full":   mapCloudOne(t, cloudConfig(), awsResource(nil), awsRecord(nil)),
		"aws nodata": mapCloudOne(t, cloudConfig(), awsResource(nil), awsNoData("NODATA")),
		"gcp full":   mapCloudOne(t, cloudConfig(), gcpResource(nil), gcpRecord(nil)),
	} {
		require.True(t, res.ok, name)
		for col := range res.row {
			assert.Contains(t, ddl, col, name)
			assert.Contains(t, cloudColumns, col, name)
		}
	}
	assert.NotContains(t, cloudColumns, "loaded_at")
	assert.NotContains(t, cloudColumns, "exporter")
	assert.NotContains(t, cloudColumns, "sampling_rate")
}

func TestCloudMap_AWSRows_NeverFillANameColumn(t *testing.T) {
	for _, rec := range []map[string]any{awsRecord(nil), awsDefaultRecord(), awsNoData("NODATA"), awsNoData("SKIPDATA")} {
		res := mapCloudOne(t, cloudConfig(), awsResource(nil), rec)

		require.True(t, res.ok)
		for _, col := range wantNameColumns {
			assert.NotContains(t, res.row, col)
		}
	}
}

func TestNameColumns_AreTheTwelveColumnsOfTheDictionary(t *testing.T) {
	var got []string
	for col := range nameColumns {
		got = append(got, col)
	}

	assert.ElementsMatch(t, wantNameColumns, got)
	assert.Len(t, nameColumns, 12)
}

func contains(s, part string) bool {
	for i := 0; i+len(part) <= len(s); i++ {
		if s[i:i+len(part)] == part {
			return true
		}
	}
	return false
}
