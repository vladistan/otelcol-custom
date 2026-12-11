// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package flowlogexporter

import (
	"net/netip"
	"regexp"
	"strings"
	"time"

	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
)

// Provider values of the cloud.provider resource attribute that select the cloud mapping.
const (
	providerAWS = "aws"
	providerGCP = "gcp"
)

// Status values of a VPC flow log record that carries no traffic and no addresses.
const (
	statusNoData   = "NODATA"
	statusSkipData = "SKIPDATA"
)

// Seconds of 2000-01-01 and 2100-01-01: the range of a valid flow time.
const (
	minTimeSec = int64(946684800)
	maxTimeSec = int64(4102444800)
)

var awsRegionInKey = regexp.MustCompile(`(?:^|/)aws-region=([^/]+)`)

// cloudColumns are the columns the cloud mapping can fill, in table order.
var cloudColumns = []string{
	"cloud", "account_id", "region", "source_file", "insert_id", "loader", "collector", "vpc_id", "peer_vpc_id",
	"subnet_id", "interface_id", "instance_id", "src_instance", "dst_instance", "srcaddr", "dstaddr", "pkt_srcaddr",
	"pkt_dstaddr", "srcport", "dstport", "protocol", "packets", "bytes", "tcp_flags", "type", "flow_direction",
	"traffic_path", "start_time", "end_time", "action", "log_status", "version", "src_k8s_cluster", "src_k8s_namespace",
	"src_k8s_pod", "src_k8s_workload", "dst_k8s_cluster", "dst_k8s_namespace", "dst_k8s_pod", "dst_k8s_workload",
	"src_service", "dst_service", "flow_type", "received_at", "ip_version",
}

// nameColumns are the columns that the dictionary of the flow table fills when an insert leaves them out.
// A row that names one of them with an empty value blocks the dictionary, so an insert names a column
// only when every row of it has a value.
var nameColumns = map[string]bool{
	"src_k8s_cluster": true, "src_k8s_namespace": true, "src_k8s_pod": true, "src_k8s_workload": true,
	"dst_k8s_cluster": true, "dst_k8s_namespace": true, "dst_k8s_pod": true, "dst_k8s_workload": true,
	"src_service": true, "dst_service": true, "src_instance": true, "dst_instance": true,
}

// cloudProvider returns the provider of a decoded VPC flow log resource, or "" for any other resource.
func cloudProvider(res pcommon.Resource) string {
	switch p := strAttr(res.Attributes(), "cloud.provider"); p {
	case providerAWS, providerGCP:
		return p
	}
	return ""
}

// mapCloud returns the row of a decoded VPC flow log record, or false when the record cannot be written.
func (m *mapper) mapCloud(res pcommon.Resource, rec plog.LogRecord) (row, bool) {
	switch cloudProvider(res) {
	case providerAWS:
		return m.mapAWS(res.Attributes(), rec)
	case providerGCP:
		return m.mapGCP(res.Attributes(), rec)
	}
	return nil, false
}

// mapAWS maps one record of an AWS VPC flow log. A NODATA or SKIPDATA record has no addresses and is
// written with empty ones; any other record needs a source and a destination address.
func (m *mapper) mapAWS(ra pcommon.Map, rec plog.LogRecord) (row, bool) {
	a := rec.Attributes()
	status := strAttr(a, "aws.vpc.flow.status")
	noTraffic := status == statusNoData || status == statusSkipData
	src, okSrc := addrAttr(a, "aws.vpc.flow.srcaddr")
	dst, okDst := addrAttr(a, "aws.vpc.flow.dstaddr")
	if !noTraffic && (!okSrc || !okDst) {
		return nil, false
	}
	start, ok := awsStart(a)
	if !ok {
		return nil, false
	}
	end, ok := recordEnd(rec)
	if !ok {
		return nil, false
	}
	r := row{
		"cloud": providerAWS, "account_id": strAttr(ra, "cloud.account.id"), "region": awsRegion(ra),
		"source_file": sourceFile(ra), "loader": m.loader, "collector": m.collector, "flow_type": "aws_vpc_flow",
		"srcaddr": addrText(src, okSrc), "dstaddr": addrText(dst, okDst),
		"srcport": int32Attr(a, "source.port"), "dstport": int32Attr(a, "destination.port"),
		"protocol": clamp32(int64Attr(a, "aws.vpc.flow.protocol")),
		"packets":  int64Attr(a, "aws.vpc.flow.packets"), "bytes": int64Attr(a, "aws.vpc.flow.bytes"),
		"action": strAttr(a, "aws.vpc.flow.action"), "log_status": status,
		"start_time": start, "end_time": end, "received_at": receivedAt(ra, rec),
	}
	for _, col := range []struct{ attr, name string }{{"aws.vpc.flow.pkt_srcaddr", "pkt_srcaddr"}, {"aws.vpc.flow.pkt_dstaddr", "pkt_dstaddr"}} {
		if addr, ok := addrAttr(a, col.attr); ok {
			r[col.name] = addr.String()
		}
	}
	for _, col := range []struct{ attr, name string }{
		{"network.interface.name", "interface_id"}, {"aws.vpc.id", "vpc_id"}, {"aws.vpc.subnet.id", "subnet_id"},
		{"host.id", "instance_id"}, {"aws.vpc.flow.traffic_path", "traffic_path"},
	} {
		if v := strAttr(a, col.attr); v != "" {
			r[col.name] = v
		}
	}
	if v, ok := intAttr(a, "aws.vpc.flow.log.version"); ok {
		r["version"] = clamp32(v)
	}
	if v, ok := intAttr(a, "network.tcp.flags"); ok {
		r["tcp_flags"] = clamp32(v)
	}
	if v := strAttr(a, "network.type"); v != "" {
		r["type"] = awsType(v)
	}
	if v := strAttr(a, "network.io.direction"); v != "" {
		r["flow_direction"] = awsDirection(v)
	}
	if v, ok := awsIPVersion(strAttr(a, "network.type"), src, okSrc, dst, okDst); ok {
		r["ip_version"] = v
	}
	return r, true
}

// mapGCP maps one record of a GCP VPC flow log. Name columns are filled only from values the log has.
func (m *mapper) mapGCP(ra pcommon.Map, rec plog.LogRecord) (row, bool) {
	a := rec.Attributes()
	src, okSrc := addrAttr(a, "source.address")
	dst, okDst := addrAttr(a, "destination.address")
	if !okSrc || !okDst {
		return nil, false
	}
	start, ok := gcpTime(strAttr(a, "gcp.vpc.flow.start_time"))
	if !ok {
		return nil, false
	}
	end, ok := gcpTime(strAttr(a, "gcp.vpc.flow.end_time"))
	if !ok {
		if end, ok = recordEnd(rec); !ok {
			end = start
		}
	}
	r := row{
		"cloud": providerGCP, "account_id": strAttr(ra, "gcp.label.project_id"), "region": strAttr(ra, "gcp.label.location"),
		"source_file": sourceFile(ra), "loader": m.loader, "collector": m.collector, "flow_type": "gcp_vpc_flow",
		"srcaddr": src.String(), "dstaddr": dst.String(), "ip_version": ipVersion(src),
		"srcport": int32Attr(a, "source.port"), "dstport": int32Attr(a, "destination.port"), "protocol": m.gcpProtocol(a),
		"packets": int64Attr(a, "gcp.vpc.flow.packets_sent"), "bytes": int64Attr(a, "gcp.vpc.flow.bytes_sent"),
		"start_time": start, "end_time": end, "received_at": receivedAt(ra, rec),
	}
	set := func(col, v string) {
		if v != "" {
			r[col] = v
		}
	}
	set("subnet_id", strAttr(ra, "gcp.label.subnetwork_name"))
	set("insert_id", strAttr(a, "log.record.uid"))
	set("vpc_id", strAttr(a, "gcp.vpc.flow.source.vpc.name"))
	set("peer_vpc_id", strAttr(a, "gcp.vpc.flow.destination.vpc.name"))
	switch strAttr(a, "gcp.vpc.flow.reporter") {
	case "SRC":
		r["flow_direction"] = "egress"
		set("instance_id", strAttr(a, "gcp.vpc.flow.source.instance.vm.name"))
	case "DEST":
		r["flow_direction"] = "ingress"
		set("instance_id", strAttr(a, "gcp.vpc.flow.destination.instance.vm.name"))
	}
	for side, prefix := range map[string]string{"src": "gcp.vpc.flow.source.", "dst": "gcp.vpc.flow.destination."} {
		set(side+"_instance", strAttr(a, prefix+"instance.vm.name"))
		set(side+"_k8s_cluster", strAttr(a, prefix+"gke.cluster.name"))
		set(side+"_k8s_namespace", strAttr(a, prefix+"gke.pod.namespace"))
		set(side+"_k8s_pod", strAttr(a, prefix+"gke.pod.name"))
		set(side+"_k8s_workload", strAttr(a, prefix+"gke.pod.workload.name"))
		set(side+"_service", strAttr(a, prefix+"google_service.name"))
	}
	return r, true
}

// gcpProtocol returns the protocol number of the record, else the number of its protocol name.
func (m *mapper) gcpProtocol(a pcommon.Map) int32 {
	if n, ok := intAttr(a, "gcp.vpc.flow.protocol"); ok {
		return clamp32(n)
	}
	if strAttr(a, "network.transport") == "" {
		return 0
	}
	return m.protocol(a)
}

// nameSet returns the name columns the row fills, as a sorted, comma-joined key; "" means none.
func nameSet(r row) string {
	var names []string
	for _, col := range nameColumnList() {
		if _, ok := r[col]; ok {
			names = append(names, col)
		}
	}
	return strings.Join(names, ",")
}

// nameColumnList returns the name columns in table order.
func nameColumnList() []string {
	var out []string
	for _, c := range tableColumns {
		if nameColumns[c.name] {
			out = append(out, c.name)
		}
	}
	return out
}

// sourceFile is bucket/key of the file the record came from, or the part that is known.
func sourceFile(ra pcommon.Map) string {
	bucket, key := strAttr(ra, "aws.s3.bucket"), strAttr(ra, "aws.s3.key")
	if bucket == "" || key == "" {
		return bucket + key
	}
	return bucket + "/" + key
}

// awsRegion reads the region from the key of the file, else from the resource.
func awsRegion(ra pcommon.Map) string {
	if m := awsRegionInKey.FindStringSubmatch(strAttr(ra, "aws.s3.key")); m != nil {
		return m[1]
	}
	return strAttr(ra, "cloud.region")
}

// receivedAt is the time the file was written to the bucket, else the time the record was observed.
func receivedAt(ra pcommon.Map, rec plog.LogRecord) time.Time {
	if t, err := time.Parse(time.RFC3339Nano, strAttr(ra, "aws.s3.last_modified")); err == nil {
		return t.UTC()
	}
	return timeOr(0, rec.ObservedTimestamp().AsTime())
}

// recordEnd is the end of the flow: the timestamp of the record, cut to the second.
func recordEnd(rec plog.LogRecord) (time.Time, bool) {
	ns := int64(rec.Timestamp())
	if !validNs(ns) {
		return time.Time{}, false
	}
	return second(time.Unix(0, ns)), true
}

// awsStart reads the start of the flow: seconds since the epoch, or a time written as text.
func awsStart(a pcommon.Map) (time.Time, bool) {
	if sec, ok := intAttr(a, "aws.vpc.flow.start"); ok {
		if sec < minTimeSec || sec >= maxTimeSec {
			return time.Time{}, false
		}
		return time.Unix(sec, 0).UTC(), true
	}
	return gcpTime(strAttr(a, "aws.vpc.flow.start"))
}

// gcpTime parses a time written as text and cuts it to the second; the time must fall in 2000 to 2100.
func gcpTime(s string) (time.Time, bool) {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil || t.Unix() < minTimeSec || t.Unix() >= maxTimeSec {
		return time.Time{}, false
	}
	return second(t), true
}

func addrText(a netip.Addr, ok bool) string {
	if !ok {
		return ""
	}
	return a.String()
}

// awsType restores the spelling of the type field of the log, which the decoder lower-cases.
func awsType(v string) string {
	switch v {
	case "ipv4":
		return "IPv4"
	case "ipv6":
		return "IPv6"
	case "efa":
		return "EFA"
	case "efa-only":
		return "EFA-only"
	}
	return v
}

// awsDirection maps the semantic-convention direction of the decoder to the values of the flow table.
func awsDirection(v string) string {
	switch v {
	case "receive":
		return "ingress"
	case "transmit":
		return "egress"
	}
	return v
}

// awsIPVersion takes the version from the type field, else from the source or destination address.
func awsIPVersion(typ string, src netip.Addr, okSrc bool, dst netip.Addr, okDst bool) (uint8, bool) {
	switch typ {
	case "ipv4":
		return 4, true
	case "ipv6":
		return 6, true
	}
	switch {
	case okSrc:
		return ipVersion(src), true
	case okDst:
		return ipVersion(dst), true
	}
	return 0, false
}
