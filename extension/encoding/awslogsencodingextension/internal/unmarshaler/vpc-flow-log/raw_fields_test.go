// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package vpcflowlog

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.uber.org/zap"

	"github.com/open-telemetry/opentelemetry-collector-contrib/extension/encoding/awslogsencodingextension/internal/constants"
)

const (
	headerDefault  = "version account-id interface-id srcaddr dstaddr srcport dstport protocol packets bytes start end action log-status"
	headerExtended = "version account-id interface-id srcaddr dstaddr srcport dstport protocol packets bytes start end action log-status vpc-id subnet-id instance-id tcp-flags type pkt-srcaddr pkt-dstaddr region az-id flow-direction traffic-path"
)

var rawKeys = []string{
	"aws.vpc.flow.srcaddr",
	"aws.vpc.flow.dstaddr",
	"aws.vpc.flow.pkt_srcaddr",
	"aws.vpc.flow.pkt_dstaddr",
	"aws.vpc.flow.protocol",
}

func decodeRaw(t *testing.T, raw bool, input string) plog.Logs {
	t.Helper()
	cfg := Config{FileFormat: constants.FileFormatPlainText, RawFields: raw}
	u, err := NewVPCFlowLogUnmarshaler(cfg, component.BuildInfo{}, zap.NewNop(), false)
	require.NoError(t, err)
	logs, err := u.UnmarshalAWSLogs(strings.NewReader(input))
	require.NoError(t, err)
	return logs
}

func firstRecord(t *testing.T, logs plog.Logs) plog.LogRecord {
	t.Helper()
	require.Equal(t, 1, logs.ResourceLogs().Len())
	records := logs.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords()
	require.GreaterOrEqual(t, records.Len(), 1)
	return records.At(0)
}

func strVal(t *testing.T, attrs pcommon.Map, key string) string {
	t.Helper()
	v, ok := attrs.Get(key)
	require.Truef(t, ok, "attribute %q is missing", key)
	return v.Str()
}

func TestRawFields_AddsTheFourAddressesAndTheProtocolNumber(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		input    string
		wantStr  map[string]string
		wantInt  map[string]int64
		wantNone []string
		// merged attributes the upstream decoder writes, which must not change
		wantMerged map[string]string
	}{
		{
			name:  "default format keeps both addresses and the protocol number",
			input: headerDefault + "\n2 111122223333 eni-0example1 192.0.2.10 198.51.100.20 44321 443 6 10 4200 1700000000 1700000060 ACCEPT OK\n",
			wantStr: map[string]string{
				"aws.vpc.flow.srcaddr": "192.0.2.10",
				"aws.vpc.flow.dstaddr": "198.51.100.20",
			},
			wantInt:    map[string]int64{"aws.vpc.flow.protocol": 6},
			wantNone:   []string{"aws.vpc.flow.pkt_srcaddr", "aws.vpc.flow.pkt_dstaddr"},
			wantMerged: map[string]string{"source.address": "192.0.2.10", "destination.address": "198.51.100.20", "network.protocol.name": "tcp"},
		},
		{
			name:  "NAT case: pkt addresses differ from srcaddr and dstaddr",
			input: headerExtended + "\n5 111122223333 eni-0example1 203.0.113.5 203.0.113.9 44321 443 6 10 4200 1700000000 1700000060 ACCEPT OK vpc-0example subnet-0example i-0example 2 IPv4 192.0.2.10 198.51.100.20 us-east-1 use1-az1 ingress 1\n",
			wantStr: map[string]string{
				"aws.vpc.flow.srcaddr":     "203.0.113.5",
				"aws.vpc.flow.dstaddr":     "203.0.113.9",
				"aws.vpc.flow.pkt_srcaddr": "192.0.2.10",
				"aws.vpc.flow.pkt_dstaddr": "198.51.100.20",
			},
			wantInt: map[string]int64{"aws.vpc.flow.protocol": 6},
			// the merged view the upstream decoder writes stays as it is
			wantMerged: map[string]string{"source.address": "192.0.2.10", "destination.address": "198.51.100.20", "network.local.address": "203.0.113.9"},
		},
		{
			name:  "pkt addresses equal to srcaddr and dstaddr",
			input: headerExtended + "\n5 111122223333 eni-0example1 192.0.2.10 198.51.100.20 44321 443 17 10 4200 1700000000 1700000060 ACCEPT OK vpc-0example subnet-0example i-0example - IPv4 192.0.2.10 198.51.100.20 us-east-1 use1-az1 egress -\n",
			wantStr: map[string]string{
				"aws.vpc.flow.srcaddr":     "192.0.2.10",
				"aws.vpc.flow.dstaddr":     "198.51.100.20",
				"aws.vpc.flow.pkt_srcaddr": "192.0.2.10",
				"aws.vpc.flow.pkt_dstaddr": "198.51.100.20",
			},
			wantInt:    map[string]int64{"aws.vpc.flow.protocol": 17},
			wantMerged: map[string]string{"source.address": "192.0.2.10", "destination.address": "198.51.100.20"},
		},
		{
			name:  "ICMP protocol number 1",
			input: headerDefault + "\n2 111122223333 eni-0example1 192.0.2.10 198.51.100.20 0 0 1 4 336 1700000000 1700000060 ACCEPT OK\n",
			wantStr: map[string]string{
				"aws.vpc.flow.srcaddr": "192.0.2.10",
				"aws.vpc.flow.dstaddr": "198.51.100.20",
			},
			wantInt: map[string]int64{"aws.vpc.flow.protocol": 1},
		},
		{
			name:  "IPv6 addresses",
			input: headerDefault + "\n2 111122223333 eni-0example1 2001:db8::10 2001:db8:1::20 44321 443 6 10 4200 1700000000 1700000060 ACCEPT OK\n",
			wantStr: map[string]string{
				"aws.vpc.flow.srcaddr": "2001:db8::10",
				"aws.vpc.flow.dstaddr": "2001:db8:1::20",
			},
			wantInt: map[string]int64{"aws.vpc.flow.protocol": 6},
		},
		{
			name:  "dash in optional fields leaves those attributes out",
			input: headerExtended + "\n5 111122223333 eni-0example1 192.0.2.10 198.51.100.20 44321 443 6 10 4200 1700000000 1700000060 ACCEPT OK - - - - IPv4 - - us-east-1 use1-az1 - -\n",
			wantStr: map[string]string{
				"aws.vpc.flow.srcaddr": "192.0.2.10",
				"aws.vpc.flow.dstaddr": "198.51.100.20",
			},
			wantInt:  map[string]int64{"aws.vpc.flow.protocol": 6},
			wantNone: []string{"aws.vpc.flow.pkt_srcaddr", "aws.vpc.flow.pkt_dstaddr"},
		},
		{
			name:  "header driven order",
			input: "protocol dstaddr srcaddr version log-status end start\n6 198.51.100.20 192.0.2.10 2 OK 1700000060 1700000000\n",
			wantStr: map[string]string{
				"aws.vpc.flow.srcaddr": "192.0.2.10",
				"aws.vpc.flow.dstaddr": "198.51.100.20",
			},
			wantInt: map[string]int64{"aws.vpc.flow.protocol": 6},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			attrs := firstRecord(t, decodeRaw(t, true, tt.input)).Attributes()
			for k, v := range tt.wantStr {
				require.Equal(t, v, strVal(t, attrs, k), k)
			}
			for k, v := range tt.wantInt {
				got, ok := attrs.Get(k)
				require.Truef(t, ok, "attribute %q is missing", k)
				require.Equal(t, pcommon.ValueTypeInt, got.Type(), k)
				require.Equal(t, v, got.Int(), k)
			}
			for _, k := range tt.wantNone {
				_, ok := attrs.Get(k)
				require.Falsef(t, ok, "attribute %q must not be set", k)
			}
			for k, v := range tt.wantMerged {
				require.Equal(t, v, strVal(t, attrs, k), k)
			}
		})
	}
}

func TestRawFields_NoDataAndSkipDataLinesStayRecords(t *testing.T) {
	t.Parallel()

	for _, status := range []string{"NODATA", "SKIPDATA"} {
		t.Run(status, func(t *testing.T) {
			t.Parallel()
			input := headerDefault + "\n2 111122223333 eni-0example1 - - - - - - - 1700000000 1700000060 - " + status + "\n"
			logs := decodeRaw(t, true, input)
			rec := firstRecord(t, logs)
			attrs := rec.Attributes()

			require.Equal(t, status, strVal(t, attrs, "aws.vpc.flow.status"))
			require.Equal(t, "eni-0example1", strVal(t, attrs, "network.interface.name"))
			require.Equal(t, "111122223333", strVal(t, logs.ResourceLogs().At(0).Resource().Attributes(), "cloud.account.id"))
			require.Equal(t, int64(1700000060), rec.Timestamp().AsTime().Unix())
			start, ok := attrs.Get("aws.vpc.flow.start")
			require.True(t, ok)
			require.Equal(t, int64(1700000000), start.Int())

			for _, k := range rawKeys {
				_, ok := attrs.Get(k)
				require.Falsef(t, ok, "attribute %q must not be set on a %s line", k, status)
			}
			_, ok = attrs.Get("source.address")
			require.False(t, ok)
		})
	}
}

func TestRawFields_OffAddsNothing(t *testing.T) {
	t.Parallel()

	input := headerExtended + "\n5 111122223333 eni-0example1 203.0.113.5 203.0.113.9 44321 443 6 10 4200 1700000000 1700000060 ACCEPT OK vpc-0example subnet-0example i-0example 2 IPv4 192.0.2.10 198.51.100.20 us-east-1 use1-az1 ingress 1\n"
	attrs := firstRecord(t, decodeRaw(t, false, input)).Attributes()
	for _, k := range rawKeys {
		_, ok := attrs.Get(k)
		require.Falsef(t, ok, "attribute %q must not be set when raw_fields is off", k)
	}
	require.Equal(t, "192.0.2.10", strVal(t, attrs, "source.address"))
}

func TestRawFields_GzipInput(t *testing.T) {
	t.Parallel()

	cfg := Config{FileFormat: constants.FileFormatPlainText, RawFields: true}
	u, err := NewVPCFlowLogUnmarshaler(cfg, component.BuildInfo{}, zap.NewNop(), false)
	require.NoError(t, err)

	input := headerDefault + "\n2 111122223333 eni-0example1 192.0.2.10 198.51.100.20 44321 443 6 10 4200 1700000000 1700000060 ACCEPT OK\n"
	logs, err := u.UnmarshalAWSLogs(compressToGZIPReader(t, []byte(input)))
	require.NoError(t, err)
	attrs := firstRecord(t, logs).Attributes()
	require.Equal(t, "192.0.2.10", strVal(t, attrs, "aws.vpc.flow.srcaddr"))
}

func TestRawFields_CloudWatchCustomFormat(t *testing.T) {
	t.Parallel()

	cfg := Config{
		FileFormat: constants.FileFormatPlainText,
		Format:     "version srcaddr dstaddr protocol",
		RawFields:  true,
	}
	u, err := NewVPCFlowLogUnmarshaler(cfg, component.BuildInfo{}, zap.NewNop(), false)
	require.NoError(t, err)

	payload := `{"messageType":"DATA_MESSAGE","owner":"111122223333","logGroup":"example-group","logStream":"eni-0example1-all","subscriptionFilters":["example"],"logEvents":[{"id":"1","timestamp":1700000000000,"message":"2 192.0.2.10 198.51.100.20 6"}]}`
	logs, err := u.UnmarshalAWSLogs(strings.NewReader(payload))
	require.NoError(t, err)
	attrs := firstRecord(t, logs).Attributes()
	require.Equal(t, "192.0.2.10", strVal(t, attrs, "aws.vpc.flow.srcaddr"))
	require.Equal(t, "198.51.100.20", strVal(t, attrs, "aws.vpc.flow.dstaddr"))
	v, ok := attrs.Get("aws.vpc.flow.protocol")
	require.True(t, ok)
	require.Equal(t, int64(6), v.Int())
}

func TestRawFields_ParquetRows(t *testing.T) {
	t.Parallel()

	cfg := Config{FileFormat: constants.FileFormatParquet, RawFields: true}
	u, err := NewVPCFlowLogUnmarshaler(cfg, component.BuildInfo{}, zap.NewNop(), false)
	require.NoError(t, err)

	logs, err := u.UnmarshalAWSLogs(readLogFile(t, "testdata", "valid_flow_log.parquet"))
	require.NoError(t, err)

	records := logs.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords()
	require.Greater(t, records.Len(), 0)
	for i := range records.Len() {
		attrs := records.At(i).Attributes()
		_, hasSrc := attrs.Get("aws.vpc.flow.srcaddr")
		_, hasMerged := attrs.Get("source.address")
		// a row that carries a source address also carries the raw one
		require.Equalf(t, hasMerged, hasSrc, "row %d", i)
		if p, ok := attrs.Get("network.protocol.name"); ok {
			n, ok := attrs.Get("aws.vpc.flow.protocol")
			require.Truef(t, ok, "row %d has protocol name %q but no number", i, p.Str())
			require.Equal(t, pcommon.ValueTypeInt, n.Type())
		}
	}
}
