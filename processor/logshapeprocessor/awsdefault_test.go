// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package logshapeprocessor

import (
	"strings"
	"testing"
)

// The ids below are invented placeholders built at run time; no real account id is in this file.
var (
	defaultAcct = strings.Repeat("0", 11) + "7"
	ownAcct     = strings.Repeat("0", 11) + "9"
)

func defaultAcctConfig() *Config {
	cfg := defaultConfig()
	cfg.AWSDefaultAccountID = defaultAcct
	return cfg
}

func acctOf(t *testing.T, cfg *Config, in input) (string, map[string]any) {
	t.Helper()
	_, res := newHarness(t, cfg).run(in)
	raw := res.Attributes().AsRaw()
	id, _ := raw["cloud.account.id"].(string)
	return id, raw
}

func TestAWSDefaultAccount_SourcesWithoutAnIdGetTheDefault(t *testing.T) {
	for _, src := range []string{"cloudtrail", "elb", "s3access", "aws.lambda"} {
		t.Run(src, func(t *testing.T) {
			id, _ := acctOf(t, defaultAcctConfig(), input{body: "invented line", attrs: map[string]any{"log.source": src}})

			if id != defaultAcct {
				t.Errorf("cloud.account.id = %q, want the default", id)
			}
		})
	}
}

func TestAWSDefaultAccount_ResourceIdIsKept(t *testing.T) {
	id, _ := acctOf(t, defaultAcctConfig(), input{
		body: "invented line", attrs: map[string]any{"log.source": "elb"}, resource: map[string]any{"cloud.account.id": ownAcct},
	})

	if id != ownAcct {
		t.Errorf("cloud.account.id = %q, want the id the record came with", id)
	}
}

func TestAWSDefaultAccount_RecordIdBlocksTheDefault(t *testing.T) {
	id, _ := acctOf(t, defaultAcctConfig(), input{
		body: "invented line", attrs: map[string]any{"log.source": "s3access", "cloud.account.id": ownAcct},
	})

	if id != "" {
		t.Errorf("resource cloud.account.id = %q, want none", id)
	}
}

func TestAWSDefaultAccount_OtherSourcesAreUnchanged(t *testing.T) {
	for _, src := range []string{"eks", "aws.cloudwatch", "lb", "nginx"} {
		t.Run(src, func(t *testing.T) {
			id, _ := acctOf(t, defaultAcctConfig(), input{body: "invented line", attrs: map[string]any{"log.source": src}})

			if id != "" {
				t.Errorf("cloud.account.id = %q, want none", id)
			}
		})
	}
}

func TestAWSDefaultAccount_NoOptionSetsNothing(t *testing.T) {
	id, _ := acctOf(t, defaultConfig(), input{body: "invented line", attrs: map[string]any{"log.source": "cloudtrail"}})

	if id != "" {
		t.Errorf("cloud.account.id = %q, want none", id)
	}
}

func TestAWSDefaultAccount_AliasAppliesToTheDefault(t *testing.T) {
	cfg := defaultAcctConfig()
	cfg.AccountAliases = map[string]string{defaultAcct: "test-ops"}
	in := s3accessAttrs(nil)

	_, res := acctOf(t, cfg, input{body: "invented line", attrs: in, resource: map[string]any{"aws.s3.bucket": "bucket-name"}})

	if res["cloud.account.name"] != "test-ops" {
		t.Errorf("cloud.account.name = %v, want test-ops", res["cloud.account.name"])
	}
}
