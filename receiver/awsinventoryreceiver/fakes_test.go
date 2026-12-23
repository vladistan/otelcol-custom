// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package awsinventoryreceiver

import (
	"context"
	"strconv"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/smithy-go"
)

var errThrottled = &smithy.GenericAPIError{Code: "RequestLimitExceeded", Message: "slow down"}

// fakeEC2 records the name of every method called. It has no other methods, so
// a write call cannot reach it through ec2API.
type fakeEC2 struct {
	mu         sync.Mutex
	calls      []string
	interfaces []types.NetworkInterface
	instances  []types.Instance
	pageSize   int
	// throttle counts the throttled answers a method gives before it succeeds.
	throttle map[string]int
	fail     map[string]error
}

func newFakeEC2() *fakeEC2 {
	return &fakeEC2{throttle: map[string]int{}, fail: map[string]error{}}
}

// enter records the call and returns the error the method owes, if any.
func (f *fakeEC2) enter(method string) error {
	f.calls = append(f.calls, method)
	if f.throttle[method] > 0 {
		f.throttle[method]--
		return errThrottled
	}
	return f.fail[method]
}

func page(n, size int, token *string) (from, to int, next *string) {
	if token != nil {
		from, _ = strconv.Atoi(*token)
	}
	to = n
	if size > 0 {
		to = min(from+size, n)
	}
	if to < n {
		next = aws.String(strconv.Itoa(to))
	}
	return from, to, next
}

func (f *fakeEC2) DescribeNetworkInterfaces(_ context.Context, in *ec2.DescribeNetworkInterfacesInput, _ ...func(*ec2.Options)) (*ec2.DescribeNetworkInterfacesOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.enter("DescribeNetworkInterfaces"); err != nil {
		return nil, err
	}
	from, to, next := page(len(f.interfaces), f.pageSize, in.NextToken)
	return &ec2.DescribeNetworkInterfacesOutput{NetworkInterfaces: f.interfaces[from:to], NextToken: next}, nil
}

// DescribeInstances returns each instance in a reservation of its own.
func (f *fakeEC2) DescribeInstances(_ context.Context, in *ec2.DescribeInstancesInput, _ ...func(*ec2.Options)) (*ec2.DescribeInstancesOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.enter("DescribeInstances"); err != nil {
		return nil, err
	}
	from, to, next := page(len(f.instances), f.pageSize, in.NextToken)
	out := &ec2.DescribeInstancesOutput{NextToken: next}
	for _, inst := range f.instances[from:to] {
		out.Reservations = append(out.Reservations, types.Reservation{Instances: []types.Instance{inst}})
	}
	return out, nil
}

func (f *fakeEC2) called() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

// fakeClients hands out one fakeEC2 per account and region; an account or an
// account and region listed in fail has no client.
type fakeClients struct {
	mu   sync.Mutex
	apis map[string]*fakeEC2
	fail map[string]error
	make func(account, region string) *fakeEC2
}

func newFakeClients(build func(account, region string) *fakeEC2) *fakeClients {
	return &fakeClients{apis: map[string]*fakeEC2{}, fail: map[string]error{}, make: build}
}

func (f *fakeClients) client(_ context.Context, acct AccountConfig, region string) (ec2API, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.fail[acct.Name]; err != nil {
		return nil, err
	}
	key := acct.Name + "/" + region
	if err := f.fail[key]; err != nil {
		return nil, err
	}
	api, ok := f.apis[key]
	if !ok {
		api = f.make(acct.Name, region)
		f.apis[key] = api
	}
	return api, nil
}

// noSleep is a retry policy that records its waits and does not wait.
func noSleep(waits *[]time.Duration) retryPolicy {
	return retryPolicy{
		attempts: 4, base: time.Second, ceiling: 4 * time.Second,
		sleep: func(_ context.Context, d time.Duration) error {
			*waits = append(*waits, d)
			return nil
		},
	}
}

func eni(id, ip, desc, instance string, secondary ...string) types.NetworkInterface {
	n := types.NetworkInterface{
		NetworkInterfaceId: aws.String(id),
		PrivateIpAddress:   aws.String(ip),
		Description:        aws.String(desc),
		SubnetId:           aws.String("subnet-" + id),
		VpcId:              aws.String("vpc-1"),
		AvailabilityZone:   aws.String("zone-a"),
		Status:             types.NetworkInterfaceStatusInUse,
		Groups:             []types.GroupIdentifier{{GroupId: aws.String("sg-1")}, {GroupId: aws.String("sg-2")}},
		PrivateIpAddresses: []types.NetworkInterfacePrivateIpAddress{{PrivateIpAddress: aws.String(ip), Primary: aws.Bool(true)}},
	}
	for _, s := range secondary {
		n.PrivateIpAddresses = append(n.PrivateIpAddresses, types.NetworkInterfacePrivateIpAddress{PrivateIpAddress: aws.String(s), Primary: aws.Bool(false)})
	}
	if instance != "" {
		n.Attachment = &types.NetworkInterfaceAttachment{InstanceId: aws.String(instance)}
	}
	return n
}

func instance(id, typ, name string) types.Instance {
	i := types.Instance{InstanceId: aws.String(id), InstanceType: types.InstanceType(typ)}
	if name != "" {
		i.Tags = []types.Tag{{Key: aws.String("env"), Value: aws.String("lab")}, {Key: aws.String("Name"), Value: aws.String(name)}}
	}
	return i
}

var smithyDenied = smithy.GenericAPIError{Code: "UnauthorizedOperation", Message: "not allowed"}
