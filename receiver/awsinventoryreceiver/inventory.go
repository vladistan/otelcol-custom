// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package awsinventoryreceiver

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/smithy-go"
)

// inventoryRow is one network interface with the facts of the instance it is attached to.
type inventoryRow struct {
	InterfaceID      string
	PrivateIP        string
	SecondaryIPs     []string
	Description      string
	InstanceID       string
	InstanceName     string
	InstanceType     string
	SubnetID         string
	VpcID            string
	AvailabilityZone string
	SecurityGroupIDs []string
	Status           string
}

// retryPolicy retries a throttled call with a doubling wait, up to ceiling.
type retryPolicy struct {
	attempts int
	base     time.Duration
	ceiling  time.Duration
	sleep    func(ctx context.Context, d time.Duration) error
}

func defaultRetry() retryPolicy {
	return retryPolicy{attempts: 5, base: time.Second, ceiling: 30 * time.Second, sleep: sleepContext}
}

func sleepContext(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

var throttleCodes = map[string]bool{
	"RequestLimitExceeded":      true,
	"Throttling":                true,
	"ThrottlingException":       true,
	"ThrottledException":        true,
	"RequestThrottled":          true,
	"RequestThrottledException": true,
	"TooManyRequestsException":  true,
	"EC2ThrottledException":     true,
}

func isThrottle(err error) bool {
	var api smithy.APIError
	return errors.As(err, &api) && throttleCodes[api.ErrorCode()]
}

// withRetry runs call until it succeeds, fails with an error that is not a
// throttle, or the attempts are spent.
func withRetry[T any](ctx context.Context, p retryPolicy, call func() (T, error)) (T, error) {
	wait := p.base
	for attempt := 1; ; attempt++ {
		out, err := call()
		if err == nil || !isThrottle(err) || attempt >= p.attempts {
			return out, err
		}
		if p.sleep == nil {
			return out, err
		}
		if sleepErr := p.sleep(ctx, wait); sleepErr != nil {
			return out, fmt.Errorf("retry stopped: %w", errors.Join(sleepErr, err))
		}
		wait = min(wait*2, p.ceiling)
	}
}

// collectRows reads every interface of the client's account and region, then
// the instances those interfaces are attached to.
func collectRows(ctx context.Context, api ec2API, p retryPolicy) ([]inventoryRow, error) {
	interfaces, err := listInterfaces(ctx, api, p)
	if err != nil {
		return nil, fmt.Errorf("describe network interfaces: %w", err)
	}
	var instances map[string]types.Instance
	if slices.ContainsFunc(interfaces, func(n types.NetworkInterface) bool { return attachedInstance(n) != "" }) {
		if instances, err = listInstances(ctx, api, p); err != nil {
			return nil, fmt.Errorf("describe instances: %w", err)
		}
	}
	rows := make([]inventoryRow, 0, len(interfaces))
	for _, n := range interfaces {
		rows = append(rows, newRow(n, instances))
	}
	return rows, nil
}

func listInterfaces(ctx context.Context, api ec2API, p retryPolicy) ([]types.NetworkInterface, error) {
	var out []types.NetworkInterface
	in := &ec2.DescribeNetworkInterfacesInput{}
	for {
		resp, err := withRetry(ctx, p, func() (*ec2.DescribeNetworkInterfacesOutput, error) {
			return api.DescribeNetworkInterfaces(ctx, in)
		})
		if err != nil {
			return nil, err
		}
		out = append(out, resp.NetworkInterfaces...)
		if resp.NextToken == nil {
			return out, nil
		}
		in.NextToken = resp.NextToken
	}
}

func listInstances(ctx context.Context, api ec2API, p retryPolicy) (map[string]types.Instance, error) {
	out := map[string]types.Instance{}
	in := &ec2.DescribeInstancesInput{}
	for {
		resp, err := withRetry(ctx, p, func() (*ec2.DescribeInstancesOutput, error) {
			return api.DescribeInstances(ctx, in)
		})
		if err != nil {
			return nil, err
		}
		for _, r := range resp.Reservations {
			for _, i := range r.Instances {
				out[aws.ToString(i.InstanceId)] = i
			}
		}
		if resp.NextToken == nil {
			return out, nil
		}
		in.NextToken = resp.NextToken
	}
}

func attachedInstance(n types.NetworkInterface) string {
	if n.Attachment == nil {
		return ""
	}
	return aws.ToString(n.Attachment.InstanceId)
}

func newRow(n types.NetworkInterface, instances map[string]types.Instance) inventoryRow {
	r := inventoryRow{
		InterfaceID:      aws.ToString(n.NetworkInterfaceId),
		PrivateIP:        aws.ToString(n.PrivateIpAddress),
		Description:      aws.ToString(n.Description),
		InstanceID:       attachedInstance(n),
		SubnetID:         aws.ToString(n.SubnetId),
		VpcID:            aws.ToString(n.VpcId),
		AvailabilityZone: aws.ToString(n.AvailabilityZone),
		Status:           string(n.Status),
	}
	for _, a := range n.PrivateIpAddresses {
		if ip := aws.ToString(a.PrivateIpAddress); ip != "" && ip != r.PrivateIP {
			r.SecondaryIPs = append(r.SecondaryIPs, ip)
		}
	}
	for _, g := range n.Groups {
		r.SecurityGroupIDs = append(r.SecurityGroupIDs, aws.ToString(g.GroupId))
	}
	if inst, ok := instances[r.InstanceID]; ok && r.InstanceID != "" {
		r.InstanceType = string(inst.InstanceType)
		for _, t := range inst.Tags {
			if aws.ToString(t.Key) == "Name" {
				r.InstanceName = aws.ToString(t.Value)
			}
		}
	}
	return r
}
