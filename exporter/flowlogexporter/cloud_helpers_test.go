// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package flowlogexporter

import (
	"testing"
	"time"

	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
)

// Fixed times of the cloud fixtures. The end of a flow is the record timestamp.
var (
	fixtureStart    = time.Date(2026, 11, 29, 3, 0, 0, 0, time.UTC)
	fixtureEnd      = fixtureStart.Add(10 * time.Minute)
	fixtureModified = time.Date(2026, 11, 29, 3, 20, 0, 0, time.UTC)
)

const (
	fixtureBucket = "example-flow-bucket"
	fixtureKey    = "AWSLogs/aws-region=eu-example-1/year=2026/month=11/day=29/hour=03/example-0001.log.parquet"
)

// cloudBatch is one decoded file: the resource attributes and the records with their attributes.
type cloudBatch struct {
	resource map[string]any
	records  []map[string]any
}

// cloudLogs builds the plog data the receiver and the decoder hand to the exporter: one resource per
// batch, and every record ends at fixtureEnd.
func cloudLogs(batches ...cloudBatch) plog.Logs {
	ld := plog.NewLogs()
	for _, b := range batches {
		rl := ld.ResourceLogs().AppendEmpty()
		if err := rl.Resource().Attributes().FromRaw(b.resource); err != nil {
			panic(err)
		}
		records := rl.ScopeLogs().AppendEmpty().LogRecords()
		for _, attrs := range b.records {
			rec := records.AppendEmpty()
			if err := rec.Attributes().FromRaw(attrs); err != nil {
				panic(err)
			}
			rec.SetTimestamp(pcommon.NewTimestampFromTime(fixtureEnd))
		}
	}
	return ld
}

// withAttrs returns a copy of base with the overrides applied; a nil value removes a key.
func withAttrs(base, over map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range base {
		out[k] = v
	}
	for k, v := range over {
		if v == nil {
			delete(out, k)
			continue
		}
		out[k] = v
	}
	return out
}

// awsResource is the resource of one decoded VPC flow log file.
func awsResource(over map[string]any) map[string]any {
	return withAttrs(map[string]any{
		"cloud.provider": "aws", "cloud.account.id": "111122223333",
		"aws.s3.bucket": fixtureBucket, "aws.s3.key": fixtureKey,
		"aws.s3.last_modified": fixtureModified.Format(time.RFC3339),
	}, over)
}

// awsRecord is a version 5 record of an OK flow with a NAT address, as the patched decoder writes it.
func awsRecord(over map[string]any) map[string]any {
	return withAttrs(map[string]any{
		"aws.vpc.flow.log.version": int64(5), "network.interface.name": "eni-0example0001",
		"aws.vpc.flow.srcaddr": "192.0.2.10", "aws.vpc.flow.dstaddr": "198.51.100.20",
		"aws.vpc.flow.pkt_srcaddr": "203.0.113.5", "aws.vpc.flow.pkt_dstaddr": "198.51.100.20",
		"source.port": int64(443), "destination.port": int64(51234), "aws.vpc.flow.protocol": int64(6),
		"aws.vpc.flow.packets": int64(10), "aws.vpc.flow.bytes": int64(4096),
		"aws.vpc.flow.start": fixtureStart.Unix(), "aws.vpc.flow.action": "ACCEPT", "aws.vpc.flow.status": "OK",
		"aws.vpc.id": "vpc-0example0001", "aws.vpc.subnet.id": "subnet-0example0001", "host.id": "i-0example0001",
		"network.tcp.flags": "19", "network.type": "ipv4", "network.io.direction": "receive", "aws.vpc.flow.traffic_path": "1",
	}, over)
}

// awsDefaultRecord is a version 2 record of the default format: no NAT fields and no extended fields.
func awsDefaultRecord() map[string]any {
	return map[string]any{
		"aws.vpc.flow.log.version": int64(2), "network.interface.name": "eni-0example0002",
		"aws.vpc.flow.srcaddr": "192.0.2.11", "aws.vpc.flow.dstaddr": "198.51.100.21",
		"source.port": int64(53), "destination.port": int64(40000), "aws.vpc.flow.protocol": int64(17),
		"aws.vpc.flow.packets": int64(2), "aws.vpc.flow.bytes": int64(200),
		"aws.vpc.flow.start": fixtureStart.Unix(), "aws.vpc.flow.action": "ACCEPT", "aws.vpc.flow.status": "OK",
	}
}

// awsNoData is a NODATA or SKIPDATA record: the decoder drops every field that the log wrote as a dash.
func awsNoData(status string) map[string]any {
	return map[string]any{
		"aws.vpc.flow.log.version": int64(5), "network.interface.name": "eni-0example0003",
		"aws.vpc.flow.start": fixtureStart.Unix(), "aws.vpc.flow.status": status,
		"aws.vpc.id": "vpc-0example0001", "aws.vpc.subnet.id": "subnet-0example0001", "host.id": "i-0example0001",
	}
}

// gcpResource is the resource of one decoded GCP VPC flow log file.
func gcpResource(over map[string]any) map[string]any {
	return withAttrs(map[string]any{
		"cloud.provider": "gcp", "gcp.label.project_id": "example-project",
		"gcp.label.location": "example-region-1", "gcp.label.subnetwork_name": "example-subnet",
		"aws.s3.bucket": fixtureBucket, "aws.s3.key": "vpcflowlogs/gcp/vpc_flows/2026/11/29/part-0001.json",
		"aws.s3.last_modified": fixtureModified.Format(time.RFC3339),
	}, over)
}

// gcpRecord is a record the reporter on the source side wrote, with GKE details on both sides.
func gcpRecord(over map[string]any) map[string]any {
	return withAttrs(map[string]any{
		"log.record.uid": "uid-0001", "source.address": "192.0.2.30", "destination.address": "198.51.100.40",
		"source.port": int64(34000), "destination.port": int64(8080), "network.transport": "tcp", "gcp.vpc.flow.protocol": int64(6),
		"gcp.vpc.flow.reporter": "SRC", "gcp.vpc.flow.bytes_sent": int64(1000), "gcp.vpc.flow.packets_sent": int64(7),
		"gcp.vpc.flow.start_time": fixtureStart.Format(time.RFC3339Nano), "gcp.vpc.flow.end_time": fixtureEnd.Format(time.RFC3339Nano),
		"gcp.vpc.flow.source.vpc.name": "example-vpc-a", "gcp.vpc.flow.destination.vpc.name": "example-vpc-b",
		"gcp.vpc.flow.source.instance.vm.name": "example-vm-a", "gcp.vpc.flow.destination.instance.vm.name": "example-vm-b",
		"gcp.vpc.flow.source.gke.cluster.name": "example-cluster", "gcp.vpc.flow.source.gke.pod.name": "pod-a",
		"gcp.vpc.flow.source.gke.pod.namespace": "ns-a", "gcp.vpc.flow.source.gke.pod.workload.name": "workload-a",
		"gcp.vpc.flow.destination.gke.cluster.name": "example-cluster", "gcp.vpc.flow.destination.gke.pod.name": "pod-b",
		"gcp.vpc.flow.destination.gke.pod.namespace": "ns-b", "gcp.vpc.flow.destination.gke.pod.workload.name": "workload-b",
		"gcp.vpc.flow.source.google_service.name": "example-service-a", "gcp.vpc.flow.destination.google_service.name": "example-service-b",
	}, over)
}

// wantNameColumns are the twelve columns that the dictionary of the flow table fills.
var wantNameColumns = []string{
	"src_k8s_cluster", "src_k8s_namespace", "src_k8s_pod", "src_k8s_workload",
	"dst_k8s_cluster", "dst_k8s_namespace", "dst_k8s_pod", "dst_k8s_workload",
	"src_service", "dst_service", "src_instance", "dst_instance",
}

// mapCloudOne maps the first record of a one-record batch through the cloud branch.
func mapCloudOne(t *testing.T, cfg *Config, resource, attrs map[string]any) mapResult {
	t.Helper()
	var res mapResult
	m := newMapper(cfg, "gateway-0", func(r string) { res.warnings = append(res.warnings, r) }, func(a string) { res.unknown = append(res.unknown, a) })
	ld := cloudLogs(cloudBatch{resource: resource, records: []map[string]any{attrs}})
	rl := ld.ResourceLogs().At(0)
	res.row, res.ok = m.mapCloud(rl.Resource(), rl.ScopeLogs().At(0).LogRecords().At(0))
	return res
}

// cloudConfig is a config for the cloud instance of the exporter: its own loader value and no queue.
func cloudConfig() *Config {
	cfg := testConfig()
	cfg.Loader = "flowlog-cloud"
	cfg.Routers = nil
	return cfg
}
