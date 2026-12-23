// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package awsinventoryreceiver

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/receiver/receivertest"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

type env struct {
	t       *testing.T
	r       *invReceiver
	sink    *consumertest.LogsSink
	reader  *sdkmetric.ManualReader
	clients *fakeClients
}

func newEnv(t *testing.T, cfg *Config, build func(account, region string) *fakeEC2) *env {
	t.Helper()
	reader := sdkmetric.NewManualReader()
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	t.Cleanup(func() { _ = provider.Shutdown(context.Background()) })
	settings := receivertest.NewNopSettings(component.MustNewType(typeStr))
	settings.MeterProvider = provider
	e := &env{t: t, reader: reader, sink: new(consumertest.LogsSink), clients: newFakeClients(build)}
	e.r = newReceiver(settings, cfg, e.sink)
	e.r.clients = e.clients
	e.r.now = func() time.Time { return time.Unix(1_700_000_000, 0) }
	e.r.retry = retryPolicy{attempts: 1}
	return e
}

func (e *env) failures() map[string]int64 {
	e.t.Helper()
	var rm metricdata.ResourceMetrics
	require.NoError(e.t, e.reader.Collect(context.Background(), &rm))
	out := map[string]int64{}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if m.Name != "otelcol_aws_inventory_failures" {
				continue
			}
			for _, dp := range m.Data.(metricdata.Sum[int64]).DataPoints {
				account, _ := dp.Attributes.Value("account")
				region, _ := dp.Attributes.Value("region")
				out[account.AsString()+"/"+region.AsString()] = dp.Value
			}
		}
	}
	return out
}

// resources maps interface id to the resource attributes of its record.
func (e *env) resources() map[string]pcommon.Map {
	out := map[string]pcommon.Map{}
	for _, ld := range e.sink.AllLogs() {
		for i := 0; i < ld.ResourceLogs().Len(); i++ {
			attrs := ld.ResourceLogs().At(i).Resource().Attributes()
			id, _ := attrs.Get("aws.network_interface.id")
			account, _ := attrs.Get("cloud.account.name")
			region, _ := attrs.Get("cloud.region")
			out[account.Str()+"/"+region.Str()+"/"+id.Str()] = attrs
		}
	}
	return out
}

func oneBox(string, string) *fakeEC2 {
	f := newFakeEC2()
	f.interfaces = append(f.interfaces, eni("eni-1", "10.0.0.5", "d", "i-1"))
	f.instances = append(f.instances, instance("i-1", "m7.large", "web-a"))
	return f
}

func TestPollEmitsOneRecordPerInterface(t *testing.T) {
	e := newEnv(t, validConfig(), oneBox)
	e.r.pollOnce(context.Background())

	got := e.resources()
	assert.Len(t, got, 3, "acct-a in two regions and acct-b in one")
	assert.Contains(t, got, "acct-a/region-2/eni-1")
	assert.Equal(t, 3, e.sink.LogRecordCount())
	assert.Empty(t, e.failures())
}

func TestFailedAccountOrRegionDoesNotStopTheOthers(t *testing.T) {
	e := newEnv(t, validConfig(), func(account, region string) *fakeEC2 {
		f := oneBox(account, region)
		if account == "acct-a" && region == "region-1" {
			f.fail["DescribeNetworkInterfaces"] = errors.New("boom")
		}
		return f
	})
	e.clients.fail["acct-b"] = errors.New("role refused")

	e.r.pollOnce(context.Background())

	got := e.resources()
	assert.Len(t, got, 1)
	assert.Contains(t, got, "acct-a/region-2/eni-1")
	assert.Equal(t, map[string]int64{"acct-a/region-1": 1, "acct-b/region-1": 1}, e.failures())

	e.r.pollOnce(context.Background())
	assert.Equal(t, map[string]int64{"acct-a/region-1": 2, "acct-b/region-1": 2}, e.failures())
}

func TestPollMakesOnlyReadCalls(t *testing.T) {
	e := newEnv(t, validConfig(), oneBox)
	e.r.pollOnce(context.Background())
	for _, key := range []string{"acct-a/region-1", "acct-a/region-2", "acct-b/region-1"} {
		api := e.clients.apis[key]
		require.NotNil(t, api, key)
		assert.Equal(t, []string{"DescribeNetworkInterfaces", "DescribeInstances"}, api.called(), key)
	}
}

func TestFailedDeliveryIsCounted(t *testing.T) {
	e := newEnv(t, validConfig(), oneBox)
	e.r.consumer = consumertest.NewErr(errors.New("downstream down"))
	e.r.pollOnce(context.Background())
	assert.Equal(t, map[string]int64{"acct-a/region-1": 1, "acct-a/region-2": 1, "acct-b/region-1": 1}, e.failures())
}

func TestStartPollsAtOnceAndShutdownStops(t *testing.T) {
	cfg := validConfig()
	cfg.CollectionInterval = time.Hour
	e := newEnv(t, cfg, oneBox)
	require.NoError(t, e.r.Start(context.Background(), componenttest.NewNopHost()))
	require.Eventually(t, func() bool { return e.sink.LogRecordCount() == 3 }, 5*time.Second, 10*time.Millisecond)
	require.NoError(t, e.r.Shutdown(context.Background()))
}

func TestRecordCarriesTheSource(t *testing.T) {
	e := newEnv(t, &Config{CollectionInterval: defaultInterval, Accounts: []AccountConfig{{Name: "acct-a", Regions: []string{"region-1"}}}}, oneBox)
	e.r.pollOnce(context.Background())
	require.Equal(t, 1, e.sink.LogRecordCount())
	rec := e.sink.AllLogs()[0].ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(0)
	src, ok := rec.Attributes().Get("log.source")
	require.True(t, ok)
	assert.Equal(t, "awsinventory", src.Str())
	assert.Equal(t, "eni-1", rec.Body().Str())
	assert.NotZero(t, rec.Timestamp())
}
