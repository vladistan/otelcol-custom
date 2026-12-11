// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package logshapeprocessor

import (
	"testing"

	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
)

// serviceTrailAttrs is an S3 row of the user billingreports: a made-up IAM user.
func serviceTrailAttrs(over map[string]any) map[string]any {
	a := map[string]any{
		"rpc.method":         "s3.amazonaws.com/HeadBucket",
		"aws.principal.type": "IAMUser",
		"user.name":          "billingreports",
		"aws.error.code":     "AccessDenied",
	}
	for k, v := range over {
		if v == nil {
			delete(a, k)
			continue
		}
		a[k] = v
	}
	return a
}

func serviceTrailRun(t *testing.T, attrs map[string]any) (plog.LogRecord, pcommon.Map) {
	t.Helper()
	lr, res := newHarness(t, cloudTrailConfig()).run(cloudTrailInput(attrs))
	return lr, res.Attributes()
}

func TestCloudTrail_AccessDeniedRowOfAPrincipal_GivesHostServiceAndError(t *testing.T) {
	lr, res := serviceTrailRun(t, serviceTrailAttrs(nil))

	if got := attrStr(t, res, "host.name"); got != "billingreports" {
		t.Fatalf("host.name = %q", got)
	}
	if got := attrStr(t, res, "service.name"); got != "s3" {
		t.Fatalf("service.name = %q", got)
	}
	w4Severity(t, lr, plog.SeverityNumberError, "ERROR")
	w4Body(t, lr, "s3:HeadBucket")
}

func TestCloudTrail_OtherErrorCode_GivesWarn(t *testing.T) {
	lr, _ := serviceTrailRun(t, serviceTrailAttrs(map[string]any{"aws.error.code": "NoSuchKey"}))

	w4Severity(t, lr, plog.SeverityNumberWarn, "WARN")
}

func TestCloudTrail_ServiceName_IsTheTextBeforeTheFirstDotOfTheEventSource(t *testing.T) {
	for source, want := range map[string]string{
		"ec2.amazonaws.com": "ec2",
		"s3.amazonaws.com":  "s3",
		"sqs.amazonaws.com": "sqs",
		"example.org":       "example",
		"nodots":            "nodots",
	} {
		t.Run(source, func(t *testing.T) {
			_, res := serviceTrailRun(t, serviceTrailAttrs(map[string]any{"rpc.method": source + "/Describe"}))

			if got := attrStr(t, res, "service.name"); got != want {
				t.Fatalf("service.name = %q, want %q", got, want)
			}
		})
	}
}

func TestCloudTrail_ServiceNameFromRpcService_ForABareEventName(t *testing.T) {
	_, res := serviceTrailRun(t, serviceTrailAttrs(map[string]any{"rpc.method": "GetObject", "rpc.service": "s3.amazonaws.com"}))

	if got := attrStr(t, res, "service.name"); got != "s3" {
		t.Fatalf("service.name = %q", got)
	}
}

func TestCloudTrail_NoErrorCodeAndNoPrincipal_GivesInfoCloudtrailSourceAndNoHost(t *testing.T) {
	attrs := serviceTrailAttrs(map[string]any{"aws.error.code": nil, "aws.principal.type": nil, "user.name": nil})

	lr, res := serviceTrailRun(t, attrs)

	w4Severity(t, lr, plog.SeverityNumberInfo, "INFO")
	if got := attrStr(t, lr.Attributes(), "log.source"); got != "cloudtrail" {
		t.Fatalf("log.source = %q", got)
	}
	absent(t, res, "host.name")
}

func TestCloudTrail_RootRow_GivesServiceRouteHostRootAndInfo(t *testing.T) {
	attrs := serviceTrailAttrs(map[string]any{
		"rpc.method": "route53.amazonaws.com/ListResourceRecordSets", "aws.principal.type": "Root",
		"user.name": nil, "aws.error.code": nil,
	})

	lr, res := serviceTrailRun(t, attrs)

	if got := attrStr(t, res, "host.name"); got != "root" {
		t.Fatalf("host.name = %q", got)
	}
	if got := attrStr(t, res, "service.name"); got != "route53" {
		t.Fatalf("service.name = %q", got)
	}
	w4Severity(t, lr, plog.SeverityNumberInfo, "INFO")
}

func TestCloudTrail_RootRowWithAnErrorCode_KeepsHostRootAndTheErrorSeverity(t *testing.T) {
	lr, res := serviceTrailRun(t, serviceTrailAttrs(map[string]any{"aws.principal.type": "Root", "user.name": nil}))

	if got := attrStr(t, res, "host.name"); got != "root" {
		t.Fatalf("host.name = %q", got)
	}
	w4Severity(t, lr, plog.SeverityNumberError, "ERROR")
}

func TestCloudTrail_NoEventSource_ServiceNameIsCloudtrail(t *testing.T) {
	_, res := serviceTrailRun(t, serviceTrailAttrs(map[string]any{"rpc.method": "GetObject"}))

	if got := attrStr(t, res, "service.name"); got != "cloudtrail" {
		t.Fatalf("service.name = %q", got)
	}
}

func TestCloudTrail_AccountAlias_StillGivesTheAccountName(t *testing.T) {
	_, res := serviceTrailRun(t, serviceTrailAttrs(nil))

	if got := attrStr(t, res, "cloud.account.name"); got != "test-ops" {
		t.Fatalf("cloud.account.name = %q", got)
	}
}
