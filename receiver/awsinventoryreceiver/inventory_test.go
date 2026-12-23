// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package awsinventoryreceiver

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The real client must satisfy the narrow interface the receiver depends on.
var _ ec2API = (*ec2.Client)(nil)

func twoInterfaces() *fakeEC2 {
	f := newFakeEC2()
	f.interfaces = append(f.interfaces,
		eni("eni-1", "10.0.0.5", "primary interface", "i-1", "10.0.0.6", "10.0.0.7"),
		eni("eni-2", "10.0.1.9", "", "i-2"),
	)
	f.instances = append(f.instances, instance("i-1", "m7.large", "web-a"), instance("i-2", "t3.small", ""))
	return f
}

func collect(t *testing.T, api ec2API, p retryPolicy) ([]inventoryRow, error) {
	t.Helper()
	return collectRows(context.Background(), api, p)
}

func TestCollectRowsTable(t *testing.T) {
	tests := []struct {
		name  string
		setup func() *fakeEC2
		want  []inventoryRow
		calls []string
	}{
		{
			name:  "two interfaces, one with secondary addresses",
			setup: twoInterfaces,
			want: []inventoryRow{
				{
					InterfaceID: "eni-1", PrivateIP: "10.0.0.5", SecondaryIPs: []string{"10.0.0.6", "10.0.0.7"},
					Description: "primary interface", InstanceID: "i-1", InstanceName: "web-a", InstanceType: "m7.large",
					SubnetID: "subnet-eni-1", VpcID: "vpc-1", AvailabilityZone: "zone-a",
					SecurityGroupIDs: []string{"sg-1", "sg-2"}, Status: "in-use",
				},
				{
					InterfaceID: "eni-2", PrivateIP: "10.0.1.9", InstanceID: "i-2", InstanceType: "t3.small",
					SubnetID: "subnet-eni-2", VpcID: "vpc-1", AvailabilityZone: "zone-a",
					SecurityGroupIDs: []string{"sg-1", "sg-2"}, Status: "in-use",
				},
			},
			calls: []string{"DescribeNetworkInterfaces", "DescribeInstances"},
		},
		{
			name: "interface without an instance keeps its description",
			setup: func() *fakeEC2 {
				f := newFakeEC2()
				f.interfaces = append(f.interfaces, eni("eni-lb", "10.0.2.4", "owner-a load balancer app/front/abc", ""))
				return f
			},
			want: []inventoryRow{{
				InterfaceID: "eni-lb", PrivateIP: "10.0.2.4", Description: "owner-a load balancer app/front/abc",
				SubnetID: "subnet-eni-lb", VpcID: "vpc-1", AvailabilityZone: "zone-a",
				SecurityGroupIDs: []string{"sg-1", "sg-2"}, Status: "in-use",
			}},
			calls: []string{"DescribeNetworkInterfaces"},
		},
		{
			name: "attached instance missing from the instance list",
			setup: func() *fakeEC2 {
				f := newFakeEC2()
				f.interfaces = append(f.interfaces, eni("eni-3", "10.0.3.3", "", "i-gone"))
				f.instances = append(f.instances, instance("i-other", "t3.small", "x"))
				return f
			},
			want: []inventoryRow{{
				InterfaceID: "eni-3", PrivateIP: "10.0.3.3", InstanceID: "i-gone",
				SubnetID: "subnet-eni-3", VpcID: "vpc-1", AvailabilityZone: "zone-a",
				SecurityGroupIDs: []string{"sg-1", "sg-2"}, Status: "in-use",
			}},
			calls: []string{"DescribeNetworkInterfaces", "DescribeInstances"},
		},
		{
			name: "paged responses are followed to the end",
			setup: func() *fakeEC2 {
				f := twoInterfaces()
				f.pageSize = 1
				return f
			},
			want:  nil, // compared by id below
			calls: []string{"DescribeNetworkInterfaces", "DescribeNetworkInterfaces", "DescribeInstances", "DescribeInstances"},
		},
		{
			name:  "no interfaces, no instance call",
			setup: newFakeEC2,
			want:  nil,
			calls: []string{"DescribeNetworkInterfaces"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := tc.setup()
			var waits []time.Duration
			rows, err := collect(t, f, noSleep(&waits))
			require.NoError(t, err)
			assert.Equal(t, tc.calls, f.called())
			assert.Empty(t, waits)
			if tc.want == nil {
				assert.Len(t, rows, len(f.interfaces))
				for i, r := range rows {
					assert.Equal(t, *f.interfaces[i].NetworkInterfaceId, r.InterfaceID)
				}
				return
			}
			assert.Equal(t, tc.want, rows)
		})
	}
}

func TestPagedResponseNamesInstancesFromEveryPage(t *testing.T) {
	f := twoInterfaces()
	f.pageSize = 1
	rows, err := collect(t, f, retryPolicy{attempts: 1})
	require.NoError(t, err)
	require.Len(t, rows, 2)
	assert.Equal(t, "web-a", rows[0].InstanceName)
	assert.Equal(t, "t3.small", rows[1].InstanceType)
}

func TestOnlyTheTwoReadCallsAreMade(t *testing.T) {
	f := twoInterfaces()
	f.pageSize = 1
	_, err := collect(t, f, retryPolicy{attempts: 1})
	require.NoError(t, err)
	allowed := map[string]bool{"DescribeNetworkInterfaces": true, "DescribeInstances": true}
	require.NotEmpty(t, f.called())
	for _, c := range f.called() {
		assert.True(t, allowed[c], "unexpected call %s", c)
	}
}

func TestThrottledCallIsRetriedWithBackoff(t *testing.T) {
	f := twoInterfaces()
	f.throttle["DescribeNetworkInterfaces"] = 2
	f.throttle["DescribeInstances"] = 1
	var waits []time.Duration
	rows, err := collect(t, f, noSleep(&waits))
	require.NoError(t, err)
	assert.Len(t, rows, 2)
	assert.Equal(t, []time.Duration{time.Second, 2 * time.Second, time.Second}, waits)
	assert.Equal(t, []string{
		"DescribeNetworkInterfaces", "DescribeNetworkInterfaces", "DescribeNetworkInterfaces",
		"DescribeInstances", "DescribeInstances",
	}, f.called())
}

func TestBackoffIsCapped(t *testing.T) {
	f := twoInterfaces()
	f.throttle["DescribeNetworkInterfaces"] = 3
	var waits []time.Duration
	p := noSleep(&waits)
	p.attempts, p.ceiling = 5, 3*time.Second
	_, err := collect(t, f, p)
	require.NoError(t, err)
	assert.Equal(t, []time.Duration{time.Second, 2 * time.Second, 3 * time.Second}, waits)
}

func TestThrottleGivesUpAfterTheAttempts(t *testing.T) {
	f := twoInterfaces()
	f.throttle["DescribeNetworkInterfaces"] = 100
	var waits []time.Duration
	_, err := collect(t, f, noSleep(&waits))
	require.Error(t, err)
	assert.True(t, isThrottle(err))
	assert.Len(t, f.called(), 4)
	assert.Len(t, waits, 3)
}

func TestOtherErrorsAreNotRetried(t *testing.T) {
	f := twoInterfaces()
	f.fail["DescribeNetworkInterfaces"] = &smithyDenied
	var waits []time.Duration
	_, err := collect(t, f, noSleep(&waits))
	require.Error(t, err)
	assert.Equal(t, []string{"DescribeNetworkInterfaces"}, f.called())
	assert.Empty(t, waits)
}

func TestCancelledContextStopsTheRetry(t *testing.T) {
	f := twoInterfaces()
	f.throttle["DescribeNetworkInterfaces"] = 100
	ctx, cancel := context.WithCancel(context.Background())
	p := retryPolicy{attempts: 5, base: time.Second, ceiling: time.Second, sleep: func(ctx context.Context, _ time.Duration) error {
		cancel()
		return ctx.Err()
	}}
	_, err := collectRows(ctx, f, p)
	require.Error(t, err)
	assert.True(t, errors.Is(err, context.Canceled))
	assert.Len(t, f.called(), 1)
}
