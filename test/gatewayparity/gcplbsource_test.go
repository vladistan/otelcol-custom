// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package gatewayparity

import (
	"context"
	"testing"

	"github.com/vladistan/otelcol-custom/processor/sourcetagprocessor"
	"github.com/vladistan/otelcol-custom/test/ottlparity"
)

// The gateway runs sourcetag before logshape: a load balancer record must get log.source lb from
// sourcetag and then be claimed by the gcplb branch, which writes the Body, severity and service.name.
func TestGatewayLoadBalancerRecordIsTaggedThenClaimedByGCPLB(t *testing.T) {
	cases := map[string]map[string]any{
		"resource type": {"gcp.resource_type": "http_load_balancer"},
		"resource id":   {"cloud.resource_id": "requests"},
	}
	for name, identity := range cases {
		t.Run(name, func(t *testing.T) { checkLoadBalancer(t, identity) })
	}
}

func checkLoadBalancer(t *testing.T, identity map[string]any) {
	t.Helper()
	res := map[string]any{
		"gcp.label.project_id":           "project-1",
		"gcp.label.backend_service_name": "backend-1",
	}
	for k, v := range identity {
		res[k] = v
	}
	in := newLogs(
		res,
		map[string]any{
			"http.request.method":       "GET",
			"http.response.status_code": int64(200),
			"url.path":                  "/health?token=secret",
			"server.address":            "app.example.org",
		},
		"raw load balancer entry",
	)
	tag := sourcetagprocessor.NewFactory()
	tagCfg := tag.CreateDefaultConfig().(*sourcetagprocessor.Config)
	tagCfg.Provider = "gcp"

	tagged, err := ottlparity.ComponentLogs(tag, tagCfg)(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	lr := tagged.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(0)
	if v, _ := lr.Attributes().Get("log.source"); v.Str() != "lb" {
		t.Fatalf("log.source after sourcetag = %q, want lb", v.Str())
	}

	shaped, err := shape(t, nil)(context.Background(), tagged)
	if err != nil {
		t.Fatal(err)
	}
	out := shaped.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(0)
	if got, want := out.Body().Str(), "GET app.example.org/health 200"; got != want {
		t.Errorf("body = %q, want %q (the gcplb branch did not claim the record)", got, want)
	}
	if v, _ := shaped.ResourceLogs().At(0).Resource().Attributes().Get("service.name"); v.Str() != "backend-1" {
		t.Errorf("service.name = %q, want backend-1", v.Str())
	}
}
