// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package logshapeprocessor

import (
	"strings"

	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"

	"github.com/vladistan/otelcol-custom/shape/principal"
)

const (
	iapServiceName    = "iap.googleapis.com"
	iapDataRead       = "DATA_READ"
	iapAuthorizations = "gcp.audit.authorization"
	iapPermissionType = "permission_type"
	iapLogNameAttr    = "cloud.resource_id"

	iapDataAccessSuffix = "%2Fdata_access"
)

// gcpIAPBranch shapes Identity-Aware Proxy data-access audit entries. It runs before gcpaudit, which
// shapes every other audit entry.
type gcpIAPBranch struct {
	aliases map[string]string
}

func newGCPIAPBranch(aliases map[string]string) *gcpIAPBranch {
	return &gcpIAPBranch{aliases: principal.MergeAliases(nil, aliases)}
}

func (*gcpIAPBranch) name() string { return "gcpiap" }

// claims takes an audit record of the IAP service whose log name is the data-access log. The decoder
// does not write the permission type, so when typed authorization entries are present they must all
// be DATA_READ; without them the log name alone decides.
func (*gcpIAPBranch) claims(r *rec) bool {
	return sourceOf(r.lr, r.res) == "audit" &&
		auditStr(r.lr.Attributes(), "gcp.audit.service.name") == iapServiceName &&
		iapIsDataAccessLog(r.res.Attributes()) &&
		iapNoOtherPermissionType(r.lr.Attributes())
}

// iapIsDataAccessLog is true when the resource attribute cloud.resource_id, the log name after /logs/,
// ends with the data-access log id.
func iapIsDataAccessLog(res pcommon.Map) bool {
	v, ok := res.Get(iapLogNameAttr)
	return ok && v.Type() == pcommon.ValueTypeStr && strings.HasSuffix(v.Str(), iapDataAccessSuffix)
}

// iapNoOtherPermissionType is false when any authorization entry names a permission type other than
// DATA_READ.
func iapNoOtherPermissionType(a pcommon.Map) bool {
	v, ok := a.Get(iapAuthorizations)
	if !ok || v.Type() != pcommon.ValueTypeSlice {
		return true
	}
	for i := 0; i < v.Slice().Len(); i++ {
		e := v.Slice().At(i)
		if e.Type() != pcommon.ValueTypeMap {
			continue
		}
		if t := auditStr(e.Map(), iapPermissionType); t != "" && t != iapDataRead {
			return false
		}
	}
	return true
}

func (b *gcpIAPBranch) parse(r *rec) error {
	a := r.lr.Attributes()
	user := auditStr(a, "user.email")
	method, resource := auditStr(a, "gcp.audit.method.name"), auditStr(a, "gcp.audit.resource.name")
	status := ""
	failed := false
	if code, ok := iapStatusCode(a); ok && code != 0 {
		failed, status = true, grpcStatusName(code)
	}
	auditSetBody(r.lr, iapBody(user, method, resource, status))

	who := user
	if who == "" {
		who = auditStr(a, "user.id")
	}
	auditService(r.res, principal.Shorten(who, nil))

	project := auditFirstStr(r, "gcp.label.project_id", "cloud.account.id")
	auditHost(r.res, project, b.aliases, false)
	setAccountName(r.res.Attributes(), project, b.aliases)

	switch {
	case failed:
		auditSetLevel(r.lr, auditWord("error"))
	case r.lr.SeverityNumber() == plog.SeverityNumberUnspecified:
		auditSetLevel(r.lr, auditWord("info"))
	}
	return nil
}

// iapStatusCode reads the RPC status code; some encoders write it as rpc.response.status_code.
func iapStatusCode(a pcommon.Map) (int64, bool) {
	if code, ok := auditInt(a, "rpc.status_code"); ok {
		return code, true
	}
	return auditInt(a, "rpc.response.status_code")
}

// iapBody joins "user method resource status", leaving out the empty parts.
func iapBody(user, method, resource, status string) string {
	var parts []string
	for _, p := range []string{user, methodPair(method), shortResource(resource), status} {
		if p != "" {
			parts = append(parts, p)
		}
	}
	return strings.Join(parts, " ")
}
