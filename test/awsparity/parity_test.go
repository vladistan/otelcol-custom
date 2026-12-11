// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// Package awsparity compares the AWS dataset, default account id and Lambda identity of the OTTL blocks
// with the sourcetag and logshape processors.
//
// The OTTL below is the text of the lab blocks transform/elb, transform/s3access-dataset,
// transform/s3access, transform/lambda and transform/cloudtrail. Each block ran in its own pipeline, so
// each case runs only its own block. The harness runs the log context only, so the resource context
// statements are written with resource.attributes, which reads and writes the same map. The lab account
// id is replaced by a placeholder.
package awsparity

import (
	"context"
	"strings"
	"testing"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/pdata/plog"

	"github.com/vladistan/otelcol-custom/processor/logshapeprocessor"
	"github.com/vladistan/otelcol-custom/processor/sourcetagprocessor"
	"github.com/vladistan/otelcol-custom/test/ottlparity"
)

// testAccount is an invented placeholder built at run time; it is not a real account id.
var testAccount = strings.Repeat("0", 11) + "7"

// blocks holds the lab OTTL per source.
func blocks() map[string][]string {
	return map[string][]string{
		"cloudtrail": {`set(attributes["data_stream.dataset"], "aws.cloudtrail") where attributes["log.source"] == "cloudtrail"`},
		"elb":        {`set(attributes["data_stream.dataset"], "aws.elb")`},
		"s3access": {
			`set(attributes["data_stream.dataset"], "aws.s3access")`,
			`set(resource.attributes["cloud.account.id"], "` + testAccount + `") where resource.attributes["cloud.account.id"] == nil`,
		},
		"aws.lambda": {
			`set(attributes["log.source"], "aws.lambda")`,
			`set(attributes["data_stream.dataset"], "aws.lambda")`,
			`set(severity_number, SEVERITY_NUMBER_INFO) where severity_number == SEVERITY_NUMBER_UNSPECIFIED`,
			`set(severity_text, "INFO") where severity_number == SEVERITY_NUMBER_INFO and severity_text == ""`,
			`set(resource.attributes["cloud.provider"], "aws")`,
			`set(resource.attributes["cloud.region"], resource.attributes["aws.region"]) where resource.attributes["aws.region"] != nil`,
			`set(resource.attributes["faas.name"], resource.attributes["cloudwatch.log.group.name"])`,
			`replace_pattern(resource.attributes["faas.name"], "^/aws/lambda/", "")`,
			`set(resource.attributes["service.name"], resource.attributes["faas.name"]) where resource.attributes["faas.name"] != nil`,
		},
	}
}

func chain(t *testing.T) ottlparity.LogsProcessor {
	t.Helper()
	st := sourcetagprocessor.NewFactory()
	stCfg := st.CreateDefaultConfig().(*sourcetagprocessor.Config)
	stCfg.Provider = "aws"
	ls := logshapeprocessor.NewFactory()
	lsCfg := ls.CreateDefaultConfig().(*logshapeprocessor.Config)
	lsCfg.Branches = []string{}
	lsCfg.AWSDefaultAccountID = testAccount
	first, second := ottlparity.ComponentLogs(st, stCfg), ottlparity.ComponentLogs(ls, component.Config(lsCfg))
	return func(ctx context.Context, in plog.Logs) (plog.Logs, error) {
		mid, err := first(ctx, in)
		if err != nil {
			return mid, err
		}
		return second(ctx, mid)
	}
}

// record builds one invented record per source, as sourcetag would receive it.
func record(source string, res map[string]any, scope string, sev plog.SeverityNumber) plog.Logs {
	ld := plog.NewLogs()
	rl := ld.ResourceLogs().AppendEmpty()
	_ = rl.Resource().Attributes().FromRaw(res)
	sl := rl.ScopeLogs().AppendEmpty()
	if scope != "" {
		sl.Scope().Attributes().PutStr("encoding.format", scope)
	}
	lr := sl.LogRecords().AppendEmpty()
	lr.Body().SetStr("invented line")
	lr.SetSeverityNumber(sev)
	if source != "" {
		lr.Attributes().PutStr("log.source", source)
	}
	lr.Attributes().PutStr("rpc.method", "ec2.amazonaws.com/RunInstances")
	return ld
}

type awsCase struct {
	name, block string
	in          plog.Logs
	approved    []string
}

// cases pairs one invented record with the OTTL block of its source and the approved differences.
func cases() []awsCase {
	lambda := map[string]any{"cloudwatch.log.group.name": "/aws/lambda/invoice-render", "aws.region": "eu-west-9"}
	return []awsCase{
		{"cloudtrail without account", "cloudtrail", record("cloudtrail", nil, "aws.cloudtrail", 0), []string{accountAttr}},
		{"cloudtrail with account", "cloudtrail", record("cloudtrail", map[string]any{"cloud.account.id": "111122223333"}, "aws.cloudtrail", 0), nil},
		{"elb without account", "elb", record("elb", nil, "aws.elbaccess", 0), []string{accountAttr}},
		{"s3access without account", "s3access", record("s3access", nil, "aws.s3access", 0), nil},
		{"s3access with account", "s3access", record("s3access", map[string]any{"cloud.account.id": "111122223333"}, "aws.s3access", 0), nil},
		{"lambda without severity", "aws.lambda", record("", lambda, "", 0), []string{accountAttr}},
		{"lambda with severity", "aws.lambda", record("", lambda, "", plog.SeverityNumberError), []string{accountAttr}},
	}
}

func TestParity_AWSRecordsMatchTheOTTLBlocks(t *testing.T) {
	for _, c := range cases() {
		t.Run(c.name, func(t *testing.T) {
			oldP, err := ottlparity.OTTLTransformLogs(blocks()[c.block]...)
			if err != nil {
				t.Fatalf("ottl: %v", err)
			}
			diffs, err := ottlparity.Compare(context.Background(), oldP, chain(t), c.in)
			if err != nil {
				t.Fatalf("compare: %v", err)
			}
			ottlparity.Check(t, onlyUnrelated(diffs), c.approved)
		})
	}
}

// accountAttr is the approved difference: the OTTL set the default account id for S3 access only; the
// processors default it for every AWS source.
const accountAttr = "resource[0].attr.cloud.account.id"

// onlyUnrelated drops event.category, cloud.service.name and the CloudTrail body, which the
// processors set and the OTTL blocks never touched.
func onlyUnrelated(diffs []ottlparity.Difference) []ottlparity.Difference {
	var out []ottlparity.Difference
	for _, d := range diffs {
		switch {
		case strings.HasSuffix(d.Key, ".attr.event.category"),
			strings.HasSuffix(d.Key, ".attr.cloud.service.name"),
			strings.HasSuffix(d.Key, ".body"):
			continue
		}
		out = append(out, d)
	}
	return out
}
