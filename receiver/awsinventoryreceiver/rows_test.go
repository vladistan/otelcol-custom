// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package awsinventoryreceiver

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/pdata/pcommon"
)

func strs(v pcommon.Value) []string {
	var out []string
	for i := 0; i < v.Slice().Len(); i++ {
		out = append(out, v.Slice().At(i).Str())
	}
	return out
}

func TestBuildLogsAttributes(t *testing.T) {
	rows := []inventoryRow{
		{
			InterfaceID: "eni-1", PrivateIP: "10.0.0.5", SecondaryIPs: []string{"10.0.0.6", "10.0.0.7"},
			Description: "primary interface", InstanceID: "i-1", InstanceName: "web-a", InstanceType: "m7.large",
			SubnetID: "subnet-1", VpcID: "vpc-1", AvailabilityZone: "zone-a",
			SecurityGroupIDs: []string{"sg-1", "sg-2"}, Status: "in-use",
		},
		{InterfaceID: "eni-lb", PrivateIP: "10.0.2.4", Description: "balancer interface", Status: "in-use"},
	}
	ld := buildLogs("v1", "acct-a", "region-1", rows, time.Unix(1_700_000_000, 0))
	require.Equal(t, 2, ld.ResourceLogs().Len())

	a := ld.ResourceLogs().At(0).Resource().Attributes()
	str := func(m pcommon.Map, k string) string {
		v, ok := m.Get(k)
		require.True(t, ok, k)
		return v.Str()
	}
	assert.Equal(t, "aws", str(a, "cloud.provider"))
	assert.Equal(t, "acct-a", str(a, "cloud.account.name"))
	assert.Equal(t, "region-1", str(a, "cloud.region"))
	assert.Equal(t, "zone-a", str(a, "cloud.availability_zone"))
	assert.Equal(t, "i-1", str(a, "host.id"))
	assert.Equal(t, "web-a", str(a, "host.name"))
	assert.Equal(t, "m7.large", str(a, "host.type"))
	hostIP, _ := a.Get("host.ip")
	assert.Equal(t, []string{"10.0.0.5", "10.0.0.6", "10.0.0.7"}, strs(hostIP))
	assert.Equal(t, "eni-1", str(a, "aws.network_interface.id"))
	assert.Equal(t, "10.0.0.5", str(a, "aws.network_interface.private_ip"))
	assert.Equal(t, "primary interface", str(a, "aws.network_interface.description"))
	assert.Equal(t, "in-use", str(a, "aws.network_interface.status"))
	assert.Equal(t, "subnet-1", str(a, "aws.subnet.id"))
	assert.Equal(t, "vpc-1", str(a, "aws.vpc.id"))
	secondary, _ := a.Get("aws.network_interface.secondary_ips")
	assert.Equal(t, []string{"10.0.0.6", "10.0.0.7"}, strs(secondary))
	groups, _ := a.Get("aws.security_group.ids")
	assert.Equal(t, []string{"sg-1", "sg-2"}, strs(groups))

	scope := ld.ResourceLogs().At(0).ScopeLogs().At(0).Scope()
	assert.Equal(t, scopeName, scope.Name())
	assert.Equal(t, "v1", scope.Version())
}

func TestBuildLogsEmptyInstanceIsPresentButEmpty(t *testing.T) {
	rows := []inventoryRow{{InterfaceID: "eni-lb", PrivateIP: "10.0.2.4", Description: "balancer interface"}}
	a := buildLogs("v1", "acct-a", "region-1", rows, time.Unix(1, 0)).ResourceLogs().At(0).Resource().Attributes()
	for _, k := range []string{"host.id", "host.name", "host.type"} {
		v, ok := a.Get(k)
		require.True(t, ok, "%s must be present", k)
		assert.Empty(t, v.Str(), k)
	}
	d, _ := a.Get("aws.network_interface.description")
	assert.Equal(t, "balancer interface", d.Str())
	secondary, ok := a.Get("aws.network_interface.secondary_ips")
	require.True(t, ok)
	assert.Zero(t, secondary.Slice().Len())
}

func TestBuildLogsWithoutRowsIsEmpty(t *testing.T) {
	assert.Zero(t, buildLogs("v1", "acct-a", "region-1", nil, time.Unix(1, 0)).ResourceLogs().Len())
}
