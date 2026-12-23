// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// Package cloudwatchmetricsreceiver reads CloudWatch metrics for many accounts,
// regions and tiers. It lists the series of each named metric, reads the
// explicit statistics of each tier with GetMetricData, and keeps the end of the
// last window so a restart neither repeats nor skips one. Each resource carries
// cloud.account.id from account_id, the role_arn or one sts:GetCallerIdentity.
package cloudwatchmetricsreceiver
