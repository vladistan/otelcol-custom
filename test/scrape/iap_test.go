// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package scrape

import (
	"context"
	"testing"

	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.opentelemetry.io/collector/pdata/plog"
)

// iapShaped runs an invented audit entry through the decoder, sourcetag/gcp and logshape as the
// logs/gcp pipeline does. Nothing is added to the decoded record: the log name the decoder writes
// to cloud.resource_id drives the claim.
func iapShaped(t *testing.T, file string) record {
	t.Helper()
	tagged := new(consumertest.LogsSink)
	out := through(t, gcpDecoder(t), newSourceTag(t, "sourcetag/gcp", tagged), tagged, compact(t, readFile(t, file)))
	shaped := new(consumertest.LogsSink)
	if err := newLogshape(t, shaped).ConsumeLogs(context.Background(), out); err != nil {
		t.Fatalf("logshape: %v", err)
	}
	return recordsOf(shaped.AllLogs()[0])[0]
}

func TestIAPDataAccess_GetsUserEmailBodyAndSeverity(t *testing.T) {
	rec := iapShaped(t, "testdata/gcp-iap-entry.json")

	wantStr(t, rec.resource, "cloud.resource_id", "cloudaudit.googleapis.com%2Fdata_access")
	wantStr(t, rec.log.Attributes(), "log.source", "audit")
	wantStr(t, rec.log.Attributes(), "user.email", "alice@example.com")
	want := "alice@example.com AuthorizeUser projects/proj-example/iap_tcp/locations/us-central1/destGroups/group-1"
	if got := rec.log.Body().Str(); got != want {
		t.Fatalf("body = %q, want %q", got, want)
	}
	if rec.log.SeverityNumber() == plog.SeverityNumberUnspecified {
		t.Fatalf("severity not set")
	}
}

func TestIAPActivityLog_IsNotClaimed(t *testing.T) {
	rec := iapShaped(t, "testdata/gcp-iap-activity-entry.json")

	if got := rec.log.Body().Str(); got != "AuthorizeUser projects/proj-example/iap_tcp/locations/us-central1/destGroups/group-1" {
		t.Fatalf("body = %q, want the gcpaudit form without the user", got)
	}
}

func TestOtherAuditService_IsNotClaimedEvenOnDataAccessLog(t *testing.T) {
	rec := iapShaped(t, "testdata/gcp-other-audit-entry.json")

	if got := rec.log.Body().Str(); got != "instances.list projects/proj-example/iap_tcp/locations/us-central1/destGroups/group-1" {
		t.Fatalf("body = %q, want the gcpaudit form", got)
	}
}
