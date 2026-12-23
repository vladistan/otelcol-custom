// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// Package awsinventoryreceiver lists the EC2 network interfaces of many
// accounts and regions and emits one log record per interface. It calls only
// DescribeNetworkInterfaces and DescribeInstances, so the role needs
// ec2:DescribeNetworkInterfaces and ec2:DescribeInstances and nothing else.
//
// Every interface attribute is on the resource, so the host feed of the flow
// dictionary reads it without change. host.id, host.name and host.type come
// from the attached instance and are empty strings for an interface without
// one, such as a load balancer or NAT gateway interface. The resource holds
// cloud.provider, cloud.account.name, cloud.region, cloud.availability_zone,
// host.ip (every private address, primary first), host.id, host.name,
// host.type, aws.network_interface.id, .description, .status, .private_ip and
// .secondary_ips, aws.subnet.id, aws.vpc.id and aws.security_group.ids. The
// record has the body of the interface id and log.source awsinventory.
package awsinventoryreceiver // import "github.com/vladistan/otelcol-custom/receiver/awsinventoryreceiver"
