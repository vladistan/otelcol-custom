// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package awsparity

import (
	"context"
	"os"
	"strings"
	"testing"

	"go.opentelemetry.io/collector/pdata/plog"

	"github.com/vladistan/otelcol-custom/processor/logshapeprocessor"
	"github.com/vladistan/otelcol-custom/processor/sourcetagprocessor"
	"github.com/vladistan/otelcol-custom/test/ottlparity"
)

const accountPlaceholder = "<your-account-id>"

// docBlockIDs names the documented transform processors of each entry of blocks.
var docBlockIDs = map[string][]string{
	"cloudtrail": {"transform/cloudtrail"},
	"elb":        {"transform/elb"},
	"s3access":   {"transform/s3access-dataset", "transform/s3access"},
	"aws.lambda": {"transform/lambda"},
}

// branchFields are the approved differences that the logshape branches add with every branch on.
var branchFields = map[string][]string{
	"cloudtrail": {"resource[0].attr.service.name", "resource[0].scope[0].record[0].severity", "resource[0].scope[0].record[0].severity_number"},
	"s3access":   {"resource[0].scope[0].record[0].attr.log.record.original"},
}

func awsSnippets(t *testing.T) (oldBlock, newBlock string) {
	t.Helper()
	doc, err := os.ReadFile("../../docs/log-shaping.md")
	if err != nil {
		t.Fatal(err)
	}
	b, err := ottlparity.MigrationBlocks(string(doc), "AWS dataset, account id and Lambda identity")
	if err != nil {
		t.Fatal(err)
	}
	if len(b) != 2 {
		t.Fatalf("%d blocks, want the OTTL and the replacement", len(b))
	}
	return b[0], b[1]
}

func chainLogs(steps ...ottlparity.LogsProcessor) ottlparity.LogsProcessor {
	return func(ctx context.Context, in plog.Logs) (plog.Logs, error) {
		var err error
		for _, p := range steps {
			if in, err = p(ctx, in); err != nil {
				return in, err
			}
		}
		return in, nil
	}
}

func documented(t *testing.T, newBlock string) ottlparity.LogsProcessor {
	t.Helper()
	newBlock = strings.ReplaceAll(newBlock, accountPlaceholder, testAccount)
	st, ls := sourcetagprocessor.NewFactory(), logshapeprocessor.NewFactory()
	stCfg, err := ottlparity.SnippetConfig(st, newBlock, "sourcetag/aws")
	if err != nil {
		t.Fatal(err)
	}
	lsCfg, err := ottlparity.SnippetConfig(ls, newBlock, "logshape")
	if err != nil {
		t.Fatal(err)
	}
	return chainLogs(ottlparity.ComponentLogs(st, stCfg), ottlparity.ComponentLogs(ls, lsCfg))
}

func TestMigrationSnippet_AWSBlocksAreTheComparedOTTL(t *testing.T) {
	oldBlock, _ := awsSnippets(t)

	for name, statements := range blocks() {
		for _, s := range statements {
			s = strings.ReplaceAll(s, testAccount, accountPlaceholder)
			if !strings.Contains(oldBlock, "- "+s+"\n") {
				t.Errorf("%s: the snippet lacks %s", name, s)
			}
		}
	}
}

func TestMigrationSnippet_AWSReplacementMatchesTheOTTLBlocks(t *testing.T) {
	oldBlock, newBlock := awsSnippets(t)
	oldBlock = strings.ReplaceAll(oldBlock, accountPlaceholder, testAccount)
	for _, c := range cases() {
		t.Run(c.name, func(t *testing.T) {
			var steps []ottlparity.LogsProcessor
			for _, id := range docBlockIDs[c.block] {
				p, err := ottlparity.SnippetLogs(oldBlock, id)
				if err != nil {
					t.Fatal(err)
				}
				steps = append(steps, p)
			}

			diffs, err := ottlparity.Compare(context.Background(), chainLogs(steps...), documented(t, newBlock), c.in)

			if err != nil {
				t.Fatal(err)
			}
			ottlparity.Check(t, onlyUnrelated(diffs), append(branchFields[c.block], c.approved...))
		})
	}
}

func TestMigrationSnippet_AWSReplacementLeavesAnUnmatchedRecordUnchanged(t *testing.T) {
	_, newBlock := awsSnippets(t)
	same := func(_ context.Context, in plog.Logs) (plog.Logs, error) { return in, nil }
	in := plog.NewLogs()
	rl := in.ResourceLogs().AppendEmpty()
	rl.Resource().Attributes().PutStr("service.name", "example-app")
	rl.ScopeLogs().AppendEmpty().LogRecords().AppendEmpty().Body().SetStr("invented line")

	diffs, err := ottlparity.Compare(context.Background(), same, documented(t, newBlock), in)

	if err != nil {
		t.Fatal(err)
	}
	ottlparity.Check(t, diffs, nil)
}
