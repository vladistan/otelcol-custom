// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package logshapeprocessor

import (
	"slices"
	"testing"

	"go.opentelemetry.io/collector/pdata/plog"
)

// The records below are invented from the documented audit entry layout; they are not captures.

const (
	iapService  = "iap.googleapis.com"
	iapMethod   = "AuthorizeUser"
	iapResource = "projects/proj-example/iap_tcp/locations/us-central1/destGroups/group-1"
)

const (
	iapDataAccessLog = "cloudaudit.googleapis.com%2Fdata_access"
	iapActivityLog   = "cloudaudit.googleapis.com%2Factivity"
)

func iapAuthorization(permissionType string) []any {
	e := map[string]any{"permission": "iap.tunnelInstances.accessViaIAP", "granted": true}
	if permissionType != "" {
		e["permission_type"] = permissionType
	}
	return []any{e}
}

// iapInput is an audit record whose resource carries the log name the decoder writes, when logName is set.
func iapInput(attrs map[string]any, logName string) input {
	in := gcpAuditInput(attrs, "")
	if logName != "" {
		in.resource["cloud.resource_id"] = logName
	}
	return in
}

func iapAttrs(service, permissionType string, extra map[string]any) map[string]any {
	a := map[string]any{
		"user.email":              "alice@example.com",
		"gcp.audit.service.name":  service,
		"gcp.audit.method.name":   iapMethod,
		"gcp.audit.resource.name": iapResource,
		"gcp.audit.authorization": iapAuthorization(permissionType),
	}
	for k, v := range extra {
		a[k] = v
	}
	return a
}

func firstClaim(t *testing.T, in input) []string {
	t.Helper()
	branches, err := newBranches(defaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	rl := in.logs().ResourceLogs().At(0)
	sl := rl.ScopeLogs().At(0)
	lr := sl.LogRecords().At(0)
	var out []string
	for _, b := range branches {
		if b.claims(&rec{lr: lr, res: rl.Resource(), scope: sl.Scope(), body: bodyText(lr)}) {
			out = append(out, b.name())
		}
	}
	return out[:min(len(out), 1)] // the first claim wins
}

func TestGCPIAP_DataReadRecord_IsShapedWithUserMethodAndResource(t *testing.T) {
	h := newHarness(t, gcpAuditConfig())

	lr, res := h.run(iapInput(iapAttrs(iapService, "DATA_READ", nil), iapDataAccessLog))

	if got := lr.Body().Str(); got != "alice@example.com AuthorizeUser "+iapResource {
		t.Fatalf("body = %q", got)
	}
	if lr.SeverityNumber() != plog.SeverityNumberInfo || lr.SeverityText() != "INFO" {
		t.Fatalf("severity = %d %q", lr.SeverityNumber(), lr.SeverityText())
	}
	if attrStr(t, lr.Attributes(), "user.email") != "alice@example.com" {
		t.Fatalf("attributes = %v", lr.Attributes().AsRaw())
	}
	r := res.Attributes()
	if attrStr(t, r, "service.name") != "alice" || attrStr(t, r, "host.name") != "test-kube" || attrStr(t, r, "cloud.account.name") != "test-kube" {
		t.Fatalf("resource = %v", r.AsRaw())
	}
}

func TestGCPIAP_FailedStatus_IsErrorAndNamed(t *testing.T) {
	h := newHarness(t, gcpAuditConfig())

	lr, _ := h.run(iapInput(iapAttrs(iapService, "DATA_READ", map[string]any{"rpc.response.status_code": "7"}), iapDataAccessLog))

	if got := lr.Body().Str(); got != "alice@example.com AuthorizeUser "+iapResource+" PERMISSION_DENIED" {
		t.Fatalf("body = %q", got)
	}
	if lr.SeverityNumber() != plog.SeverityNumberError {
		t.Fatalf("severity = %d", lr.SeverityNumber())
	}
}

func TestGCPIAP_StatusZero_IsInfo(t *testing.T) {
	h := newHarness(t, gcpAuditConfig())

	lr, _ := h.run(iapInput(iapAttrs(iapService, "DATA_READ", map[string]any{"rpc.status_code": "0"}), iapDataAccessLog))

	if lr.SeverityNumber() != plog.SeverityNumberInfo {
		t.Fatalf("severity = %d", lr.SeverityNumber())
	}
}

func TestGCPIAP_Claims_OnlyIAPDataAccess(t *testing.T) {
	mixed := map[string]any{
		"gcp.audit.service.name": iapService,
		"gcp.audit.authorization": []any{
			map[string]any{"permission_type": "DATA_READ"},
			map[string]any{"permission_type": "ADMIN_READ"},
		},
	}
	cases := []struct {
		name    string
		attrs   map[string]any
		logName string
		want    []string
	}{
		{"data access without a permission type", iapAttrs(iapService, "", nil), iapDataAccessLog, []string{"gcpiap"}},
		{"data access with DATA_READ", iapAttrs(iapService, "DATA_READ", nil), iapDataAccessLog, []string{"gcpiap"}},
		{"data access with DATA_WRITE", iapAttrs(iapService, "DATA_WRITE", nil), iapDataAccessLog, []string{"gcpaudit"}},
		{"data access with ADMIN_READ", iapAttrs(iapService, "ADMIN_READ", nil), iapDataAccessLog, []string{"gcpaudit"}},
		{"data access with mixed types", mixed, iapDataAccessLog, []string{"gcpaudit"}},
		{"activity log name", iapAttrs(iapService, "", nil), iapActivityLog, []string{"gcpaudit"}},
		{"system event log name", iapAttrs(iapService, "", nil), "cloudaudit.googleapis.com%2Fsystem_event", []string{"gcpaudit"}},
		{"policy log name", iapAttrs(iapService, "", nil), "cloudaudit.googleapis.com%2Fpolicy", []string{"gcpaudit"}},
		{"missing log name", iapAttrs(iapService, "DATA_READ", nil), "", []string{"gcpaudit"}},
		{"other service with data access", iapAttrs("compute.googleapis.com", "", nil), iapDataAccessLog, []string{"gcpaudit"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := firstClaim(t, iapInput(c.attrs, c.logName)); !slices.Equal(got, c.want) {
				t.Fatalf("first claim by %v, want %v", got, c.want)
			}
		})
	}
}

func TestGCPIAP_OtherAudit_StaysWithGCPAudit(t *testing.T) {
	h := newHarness(t, gcpAuditConfig())
	attrs := iapAttrs("compute.googleapis.com", "DATA_READ", map[string]any{"gcp.audit.method.name": "v1.compute.instances.list"})

	in := iapInput(attrs, iapDataAccessLog)
	in.body = "v1.compute.instances.list"

	lr, _ := h.run(in)

	if got := lr.Body().Str(); got != "instances.list" {
		t.Fatalf("body = %q", got)
	}
	if lr.SeverityNumber() != plog.SeverityNumberUnspecified {
		t.Fatalf("severity = %d", lr.SeverityNumber())
	}
}

func TestGCPIAP_BranchPrecedesGCPAudit(t *testing.T) {
	if slices.Index(branchNames, "gcpiap") >= slices.Index(branchNames, "gcpaudit") || slices.Index(branchNames, "gcpiap") < 0 {
		t.Fatalf("gcpiap must come before gcpaudit in %v", branchNames)
	}
}
