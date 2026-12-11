// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// Package cloudtrailparity compares the 0.3.19 output of CloudTrail rows with the output of the current
// logshape rules and lists every difference. Exactly four kinds are approved: service.name is the short
// service of the event source, host.name is the calling principal, a row with no error code gets INFO, and
// an account root principal gets host.name "root" where 0.3.19 gave the account alias or id.
package cloudtrailparity

import (
	"context"
	"strings"
	"testing"

	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"

	"github.com/vladistan/otelcol-custom/processor/logshapeprocessor"
	"github.com/vladistan/otelcol-custom/test/ottlparity"
)

const (
	rec     = "resource[0].scope[0].record[0]"
	svcKey  = "resource[0].attr.service.name"
	hostKey = "resource[0].attr.host.name"
	acctKey = "resource[0].attr.cloud.account.name"
)

// stored is what 0.3.19 wrote for a row: the values of the rows read from the lab store, with names replaced.
type stored struct {
	service, host, severity string
}

type row struct {
	name    string
	attrs   map[string]any
	account string
	old     stored
	// The values of the current rules; an empty host means no host.name is set.
	service, host, severity string
}

const (
	acct      = "111122223333"
	noAlias   = "444455556666"
	aliasName = "example-alias"
)

func rows() []row {
	assumed := func(role, session string) map[string]any {
		return map[string]any{"aws.principal.type": "AssumedRole", "aws.principal.arn": "arn:aws:sts::" + acct + ":assumed-role/" + role + "/" + session}
	}
	user := func(name string) map[string]any {
		return map[string]any{"aws.principal.type": "IAMUser", "user.name": name}
	}
	with := func(base map[string]any, kv ...any) map[string]any {
		out := map[string]any{}
		for k, v := range base {
			out[k] = v
		}
		for i := 0; i < len(kv); i += 2 {
			out[kv[i].(string)] = kv[i+1]
		}
		return out
	}
	return []row{
		// Error rows: the severity is as in 0.3.19.
		{"lambda not found", with(assumed("ExampleSlr", "resource-explorer-2"), "rpc.method", "lambda.amazonaws.com/GetPolicy", "aws.error.code", "ResourceNotFoundException"), acct,
			stored{"ExampleSlr/resource-explorer-2", aliasName, "WARN"}, "lambda", "ExampleSlr/resource-explorer-2", "WARN"},
		{"rds invalid parameter", with(assumed("ExampleSlr", "resource-explorer-2"), "rpc.method", "rds.amazonaws.com/DescribeDBEngineVersions", "aws.error.code", "InvalidParameterValueException"), acct,
			stored{"ExampleSlr/resource-explorer-2", aliasName, "WARN"}, "rds", "ExampleSlr/resource-explorer-2", "WARN"},
		{"s3 access denied for a service", map[string]any{"rpc.method": "s3.amazonaws.com/HeadBucket", "aws.principal.type": "AWSService", "aws.user_identity.invoked_by": "billingreports.amazonaws.com", "aws.error.code": "AccessDenied"}, acct,
			stored{"billingreports", aliasName, "ERROR"}, "s3", "billingreports", "ERROR"},
		// Error-free rows: 0.3.19 left the severity unset.
		{"xray assumed role", with(assumed("ExampleApiSlr", "xray-daemon-1"), "rpc.method", "xray.amazonaws.com/GetSamplingRules"), acct,
			stored{"ExampleApiSlr/xray-daemon-1", aliasName, ""}, "xray", "ExampleApiSlr/xray-daemon-1", "INFO"},
		{"ssm machine session", with(assumed("ExampleSsmRole", "1700000000000000000"), "rpc.method", "ssm.amazonaws.com/UpdateInstanceInformation"), acct,
			stored{"ExampleSsmRole", aliasName, ""}, "ssm", "ExampleSsmRole", "INFO"},
		{"ssm iam user", with(user("example-user-1"), "rpc.method", "ssm.amazonaws.com/GetParameter"), acct,
			stored{"example-user-1", aliasName, ""}, "ssm", "example-user-1", "INFO"},
		{"athena iam user", with(user("example-user-2"), "rpc.method", "athena.amazonaws.com/GetQueryResults"), acct,
			stored{"example-user-2", aliasName, ""}, "athena", "example-user-2", "INFO"},
		{"route53 root", map[string]any{"rpc.method": "route53.amazonaws.com/ListResourceRecordSets", "aws.principal.type": "Root", "user.name": "root"}, acct,
			stored{"cloudtrail", aliasName, ""}, "route53", "root", "INFO"},
		{"logs lambda role", with(assumed("ExampleLambdaRole", "example-fn"), "rpc.method", "logs.amazonaws.com/CreateLogStream"), acct,
			stored{"ExampleLambdaRole", aliasName, ""}, "logs", "ExampleLambdaRole/example-fn", "INFO"},
		{"ec2 long principal is cut", with(assumed("ExampleAutoScalingServiceLinkedRole", "AutoScaling"), "rpc.method", "ec2.amazonaws.com/DescribeInstances"), acct,
			stored{"ExampleAutoScalingServiceLinkedR", aliasName, ""}, "ec2", "", "INFO"},
		{"iam account without an alias", with(assumed("ExampleOrgsSlr", "session-1"), "rpc.method", "iam.amazonaws.com/ListRoles"), noAlias,
			stored{"ExampleOrgsSlr/session-1", noAlias, ""}, "iam", "ExampleOrgsSlr/session-1", "INFO"},
	}
}

func input(r row) plog.Logs {
	ld := plog.NewLogs()
	rl := ld.ResourceLogs().AppendEmpty()
	_ = rl.Resource().Attributes().FromRaw(map[string]any{"cloud.account.id": r.account, "cloud.provider": "aws"})
	lr := rl.ScopeLogs().AppendEmpty().LogRecords().AppendEmpty()
	lr.Body().SetStr("raw")
	attrs := map[string]any{"log.source": "cloudtrail", "event.category": "audit"}
	for k, v := range r.attrs {
		attrs[k] = v
	}
	_ = lr.Attributes().FromRaw(attrs)
	return ld
}

// oldProcessor is the current rules with the three fields set to what 0.3.19 stored: the lab store keeps
// outputs only, so every other field is the same on both sides by construction.
func oldProcessor(newP ottlparity.LogsProcessor, s stored) ottlparity.LogsProcessor {
	return func(ctx context.Context, in plog.Logs) (plog.Logs, error) {
		out, err := newP(ctx, in)
		if err != nil {
			return out, err
		}
		rl := out.ResourceLogs().At(0)
		rl.Resource().Attributes().PutStr("service.name", s.service)
		rl.Resource().Attributes().PutStr("host.name", s.host)
		lr := rl.ScopeLogs().At(0).LogRecords().At(0)
		lr.SetSeverityText(s.severity)
		lr.SetSeverityNumber(plog.SeverityNumberUnspecified)
		switch s.severity {
		case "WARN":
			lr.SetSeverityNumber(plog.SeverityNumberWarn)
		case "ERROR":
			lr.SetSeverityNumber(plog.SeverityNumberError)
		}
		return out, nil
	}
}

func newProcessor(t *testing.T) ottlparity.LogsProcessor {
	t.Helper()
	f := logshapeprocessor.NewFactory()
	cfg := f.CreateDefaultConfig().(*logshapeprocessor.Config)
	cfg.AccountAliases = map[string]string{acct: aliasName}
	return ottlparity.ComponentLogs(f, cfg)
}

func hostOf(m pcommon.Map) string {
	if v, ok := m.Get("host.name"); ok {
		return v.Str()
	}
	return ""
}

func TestCloudTrailRows_RootRowDiffersFrom0319OnlyInServiceHostAndSeverity(t *testing.T) {
	newP := newProcessor(t)
	for _, r := range rows() {
		if r.host != "root" {
			continue
		}
		diffs, err := ottlparity.Compare(context.Background(), oldProcessor(newP, r.old), newP, input(r))
		if err != nil {
			t.Fatal(err)
		}
		ottlparity.Check(t, diffs, []string{svcKey, hostKey, rec + ".severity", rec + ".severity_number"})
		found := false
		for _, d := range diffs {
			if d.Key == hostKey {
				found = true
				if d.Old != "Str:"+aliasName || d.New != "Str:root" {
					t.Errorf("host.name: old %q, new %q", d.Old, d.New)
				}
			}
		}
		if !found {
			t.Error("host.name does not differ")
		}
	}
}

func TestCloudTrailRows_DifferFrom0319InExactlyTheFourApprovedWays(t *testing.T) {
	newP := newProcessor(t)
	for _, r := range rows() {
		t.Run(r.name, func(t *testing.T) {
			diffs, err := ottlparity.Compare(context.Background(), oldProcessor(newP, r.old), newP, input(r))
			if err != nil {
				t.Fatal(err)
			}

			approved := []string{svcKey, hostKey}
			if r.old.severity == "" {
				approved = append(approved, rec+".severity", rec+".severity_number")
			}
			if r.old.host == noAlias {
				// An account with no alias had its id as host.name; no cloud.account.name is set on either side.
				approved = []string{svcKey, hostKey, rec + ".severity", rec + ".severity_number"}
			}
			ottlparity.Check(t, diffs, approved)

			out, err := newP(context.Background(), input(r))
			if err != nil {
				t.Fatal(err)
			}
			res := out.ResourceLogs().At(0).Resource().Attributes()
			lr := out.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(0)
			if v, _ := res.Get("service.name"); v.Str() != r.service {
				t.Errorf("service.name = %q, want %q", v.Str(), r.service)
			}
			switch got := hostOf(res); {
			case r.host == "" && strings.HasPrefix(r.name, "ec2 long"):
				if len(got) > 32 || !strings.HasPrefix(got, "ExampleAutoScaling") {
					t.Errorf("host.name = %q, want the principal cut to 32 characters", got)
				}
			case got != r.host:
				t.Errorf("host.name = %q, want %q", got, r.host)
			}
			if lr.SeverityText() != r.severity {
				t.Errorf("severity = %q, want %q", lr.SeverityText(), r.severity)
			}
			if v, _ := lr.Attributes().Get("log.source"); v.Str() != "cloudtrail" {
				t.Errorf("log.source = %q", v.Str())
			}
		})
	}
}

func TestCloudTrailRows_ErrorRowsKeepTheirSeverity(t *testing.T) {
	newP := newProcessor(t)
	for _, r := range rows() {
		if r.old.severity == "" {
			continue
		}
		diffs, err := ottlparity.Compare(context.Background(), oldProcessor(newP, r.old), newP, input(r))
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range diffs {
			if strings.Contains(d.Key, "severity") {
				t.Errorf("%s: severity differs at %s: old %s, new %s", r.name, d.Key, d.Old, d.New)
			}
		}
	}
}
