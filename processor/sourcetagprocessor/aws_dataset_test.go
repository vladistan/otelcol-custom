// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package sourcetagprocessor

import (
	"testing"

	"go.opentelemetry.io/collector/pdata/plog"
)

// The log group and region values below are invented for these tests.
const invLambdaGroup = "/aws/lambda/invoice-render"

func lambdaInput(sev plog.SeverityNumber, text string) input {
	return input{
		res:          map[string]string{"cloudwatch.log.group.name": invLambdaGroup, "aws.region": "eu-west-9"},
		body:         "START RequestId: invented",
		severity:     sev,
		severityText: text,
	}
}

func TestAWSDataset_EachSourceGetsItsDataset(t *testing.T) {
	for _, c := range []struct {
		name string
		in   input
		want string
	}{
		{"cloudtrail", input{scope: cloudTrail}, "aws.cloudtrail"},
		{"elb", input{scope: map[string]string{"encoding.format": "aws.elbaccess"}}, "aws.elb"},
		{"s3access", input{scope: map[string]string{"encoding.format": "aws.s3access"}}, "aws.s3access"},
		{"lambda", lambdaInput(0, ""), "aws.lambda"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, lr := tag(t, "aws", c.in)

			wantStr(t, lr.Attributes(), "data_stream.dataset", c.want)
		})
	}
}

func TestAWSDataset_OtherSourcesGetNoDataset(t *testing.T) {
	for name, in := range map[string]input{
		"eks":        {res: ekGroup},
		"cloudwatch": {res: map[string]string{"cloudwatch.log.group.name": "/aws/ecs/api"}},
		"untagged":   {},
	} {
		t.Run(name, func(t *testing.T) {
			_, lr := tag(t, "aws", in)

			wantAbsent(t, lr.Attributes(), "data_stream.dataset")
		})
	}
}

func TestAWSLambda_RecordGetsIdentityFromLogGroup(t *testing.T) {
	res, lr := tag(t, "aws", lambdaInput(0, ""))

	wantStr(t, lr.Attributes(), "log.source", "aws.lambda")
	wantStr(t, lr.Attributes(), "event.category", "application")
	wantStr(t, res, "faas.name", "invoice-render")
	wantStr(t, res, "service.name", "invoice-render")
	wantStr(t, res, "cloud.provider", "aws")
	wantStr(t, res, "cloud.region", "eu-west-9")
}

func TestAWSLambda_RecordWithoutSeverityGetsInfo(t *testing.T) {
	_, lr := tag(t, "aws", lambdaInput(0, ""))

	if lr.SeverityNumber() != plog.SeverityNumberInfo || lr.SeverityText() != "INFO" {
		t.Errorf("severity = %v %q, want INFO", lr.SeverityNumber(), lr.SeverityText())
	}
}

func TestAWSLambda_RecordWithSeverityKeepsIt(t *testing.T) {
	_, lr := tag(t, "aws", lambdaInput(plog.SeverityNumberError, "ERROR"))

	if lr.SeverityNumber() != plog.SeverityNumberError || lr.SeverityText() != "ERROR" {
		t.Errorf("severity = %v %q, want ERROR kept", lr.SeverityNumber(), lr.SeverityText())
	}
}

func TestAWSLambda_OtherGroupGetsNoLambdaIdentity(t *testing.T) {
	res, lr := tag(t, "aws", input{res: map[string]string{"cloudwatch.log.group.name": "/aws/ecs/api"}})

	wantAbsent(t, res, "faas.name")
	wantAbsent(t, res, "service.name")
	wantAbsent(t, res, "cloud.provider")
	if lr.SeverityNumber() != plog.SeverityNumberUnspecified {
		t.Errorf("severity = %v, want unset", lr.SeverityNumber())
	}
}
