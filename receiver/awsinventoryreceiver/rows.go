// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package awsinventoryreceiver

import (
	"time"

	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
)

const (
	scopeName = "github.com/vladistan/otelcol-custom/receiver/awsinventoryreceiver"
	logSource = "awsinventory"
)

func putStrings(attrs pcommon.Map, key string, values []string) {
	s := attrs.PutEmptySlice(key)
	for _, v := range values {
		s.AppendEmpty().SetStr(v)
	}
}

// buildLogs makes one resource and one record per interface. The interface
// facts are resource attributes because the host feed of the flow dictionary
// reads resource attributes.
func buildLogs(version, account, region string, rows []inventoryRow, now time.Time) plog.Logs {
	ld := plog.NewLogs()
	ts := pcommon.NewTimestampFromTime(now)
	for _, row := range rows {
		rl := ld.ResourceLogs().AppendEmpty()
		a := rl.Resource().Attributes()
		a.PutStr("cloud.provider", "aws")
		a.PutStr("cloud.account.name", account)
		a.PutStr("cloud.region", region)
		a.PutStr("cloud.availability_zone", row.AvailabilityZone)
		a.PutStr("host.id", row.InstanceID)
		a.PutStr("host.name", row.InstanceName)
		a.PutStr("host.type", row.InstanceType)
		putStrings(a, "host.ip", append([]string{row.PrivateIP}, row.SecondaryIPs...))
		a.PutStr("aws.network_interface.id", row.InterfaceID)
		a.PutStr("aws.network_interface.description", row.Description)
		a.PutStr("aws.network_interface.status", row.Status)
		a.PutStr("aws.network_interface.private_ip", row.PrivateIP)
		putStrings(a, "aws.network_interface.secondary_ips", row.SecondaryIPs)
		a.PutStr("aws.subnet.id", row.SubnetID)
		a.PutStr("aws.vpc.id", row.VpcID)
		putStrings(a, "aws.security_group.ids", row.SecurityGroupIDs)

		sl := rl.ScopeLogs().AppendEmpty()
		sl.Scope().SetName(scopeName)
		sl.Scope().SetVersion(version)
		rec := sl.LogRecords().AppendEmpty()
		rec.SetTimestamp(ts)
		rec.SetObservedTimestamp(ts)
		rec.Body().SetStr(row.InterfaceID)
		rec.Attributes().PutStr("log.source", logSource)
	}
	return ld
}
