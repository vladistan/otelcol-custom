// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package scrape

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The Pod object fixtures are shared with test/podobjects, which runs the sample config
// statements on the same Pod objects and checks the attributes that this test stores.
const podObjectFixtures = "testdata/flowdict/pod_objects.json"

type podObjectCase struct {
	Name     string            `json:"name"`
	At       int               `json:"at"`
	Resource map[string]string `json:"resource"`
	Existing map[string]string `json:"existing"`
	Expect   map[string]string `json:"expect"`
}

var timePlaceholder = regexp.MustCompile(`\{\{t:(-?\d+)\}\}`)

func loadPodObjects(t *testing.T, anchor int64) []podObjectCase {
	t.Helper()
	raw := readText(t, podObjectFixtures)
	raw = timePlaceholder.ReplaceAllStringFunc(raw, func(m string) string {
		sec, _ := strconv.Atoi(timePlaceholder.FindStringSubmatch(m)[1])
		return time.Unix(anchor+int64(sec), 0).UTC().Format(time.RFC3339)
	})
	var doc struct {
		Cases []podObjectCase `json:"cases"`
	}
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatalf("parse %s: %v", podObjectFixtures, err)
	}
	if len(doc.Cases) == 0 {
		t.Fatalf("%s holds no case", podObjectFixtures)
	}
	return doc.Cases
}

func sqlMap(m map[string]string) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var kv []string
	for _, k := range keys {
		kv = append(kv, fmt.Sprintf("'%s','%s'", k, strings.ReplaceAll(m[k], "'", "''")))
	}
	return "map(" + strings.Join(kv, ",") + ")"
}

// objectRow stores one record of the cluster collector: the record attributes that the
// install sets and the ones the sample config adds.
func objectRow(anchor int64, offset int, res, rec map[string]string) string {
	return fmt.Sprintf("INSERT INTO default.otel_logs (Timestamp, ResourceAttributes, LogAttributes) VALUES (toDateTime64(%d, 9), %s, %s);\n",
		anchor+int64(offset), sqlMap(res), sqlMap(rec))
}

func (c podObjectCase) row(anchor int64) string {
	rec := map[string]string{}
	for k, v := range c.Existing {
		rec[k] = v
	}
	for k, v := range c.Expect {
		rec[k] = v
	}
	return objectRow(anchor, c.At, c.Resource, rec)
}

// setupPodObjectServer starts a server with the dictionary SQL, including the Pod object feed.
func setupPodObjectServer(t *testing.T) *chServer {
	t.Helper()
	s := startClickHouse(t)
	s.must(t, readText(t, filepath.Join(flowDictDir, "tables.sql")))
	for _, f := range []string{"00-reader-account", "01-endpoint-seen", "02-endpoint-feeds", "03-endpoint-range-view", "04-endpoint-dict", "05-endpoint-feed-pod-objects"} {
		s.must(t, singleNode(readText(t, filepath.Join(flowSQLDir, f+".sql"))))
	}
	s.must(t, singleNode(readText(t, filepath.Join(flowSQLDir, "migrations/001-flow-log-name-defaults.sql"))))
	return s
}

// podObjectLogs holds the Pod object records, the container logs of one of the pods, and two
// records the Pod object feed must leave alone.
func podObjectLogs(t *testing.T, anchor int64) string {
	t.Helper()
	var b strings.Builder
	for _, c := range loadPodObjects(t, anchor) {
		b.WriteString(c.row(anchor))
	}
	// The container logs of pod-web (feed 1): the pod is known by name and service there.
	web := pod{"aws", "192.0.2.60", "u1", "pod-web", "node-1", "web", "svc-web", "cluster-a", "ns-1", nil, -16200, -60}
	b.WriteString(web.rows(anchor))
	res := map[string]string{"cloud.provider": "aws", "k8s.cluster.name": "cluster-a"}
	// A record of another object kind that carries a pod address and uid.
	b.WriteString(objectRow(anchor, -100, res, map[string]string{
		"k8s.resource.name": "events", "k8s.pod.uid": "u-event", "k8s.pod.ip": "192.0.2.66"}))
	// A Pod object with an address and no uid.
	b.WriteString(objectRow(anchor, -100, res, map[string]string{
		"k8s.resource.name": "pods", "k8s.pod.ip": "192.0.2.67", "k8s.pod.phase": "Running"}))
	return b.String()
}

func podObjectFlows() []flow {
	const dst = "198.51.100.99"
	return []flow{
		{"p1-web-before-start", "aws", "192.0.2.60", dst, -18060},
		{"p1-web-exact-start", "aws", "192.0.2.60", dst, -17900},
		{"p2-del-in", "aws", "192.0.2.61", dst, -4 * hour},
		{"p2-del-end", "aws", "192.0.2.61", dst, -3 * hour},
		{"p2-gap", "aws", "192.0.2.61", dst, -3*hour + 60},
		{"p2-new-start", "aws", "192.0.2.61", dst, -3*hour + 120},
		{"p3-job-end", "aws", "192.0.2.62", dst, -hour},
		{"p3-job-after", "aws", "192.0.2.62", dst, -hour + 1},
		{"p4-dual-v6", "aws", "2001:db8::63", dst, -30 * 60},
		{"p5-shared-node", "aws", "192.0.2.64", dst, -3 * hour},
		{"p6-shared-end", "aws", "192.0.2.65", dst, -2 * hour},
		{"p6-shared-after", "aws", "192.0.2.65", dst, -2*hour + 1},
		{"p7-event-address", "aws", "192.0.2.66", dst, -30 * 60},
		{"p7-no-uid-address", "aws", "192.0.2.67", dst, -30 * 60},
	}
}

func TestFlowDict_PodObjectsGiveExactRanges(t *testing.T) {
	s := setupPodObjectServer(t)
	anchor := time.Now().UTC().Unix()
	s.must(t, podObjectLogs(t, anchor))
	s.must(t, "SYSTEM RELOAD DICTIONARY flowlogs.endpoint_dict")

	ranges := s.must(t, fmt.Sprintf(rangeSelect, anchor))
	compareGolden(t, "pod_objects_ranges.tsv", ranges)
	for _, name := range []string{"pod-pending", "u-event"} {
		if strings.Contains(ranges, name) {
			t.Errorf("%s must not give a range", name)
		}
	}

	var vals []string
	for _, f := range podObjectFlows() {
		vals = append(vals, f.values(anchor))
	}
	s.must(t, fmt.Sprintf("INSERT INTO flowlogs.flow_log (%s) VALUES %s;\n", flowColumns, strings.Join(vals, ",")))
	compareGolden(t, "pod_objects_enriched.tsv", s.must(t, flowSelect))
}

func TestFlowDict_PodObjectFeedNeedsNoColumnOfTheLogFeeds(t *testing.T) {
	s := setupPodObjectServer(t)
	anchor := time.Now().UTC().Unix()
	// The same Pod object records alone: the pod feed and the host feed see nothing, and the
	// ranges still come out of the Pod objects.
	var b strings.Builder
	for _, c := range loadPodObjects(t, anchor) {
		b.WriteString(c.row(anchor))
	}
	s.must(t, b.String())
	if got := strings.TrimSpace(s.must(t, "SELECT count() FROM flowlogs.endpoint_seen WHERE src NOT IN ('k8s_pod_obj') FORMAT TSV")); got != "0" {
		t.Errorf("rows from the log feeds: %s, want 0", got)
	}
	if got := strings.TrimSpace(s.must(t, "SELECT count() FROM flowlogs.endpoint_seen FORMAT TSV")); got == "0" {
		t.Error("the Pod object feed stored nothing")
	}
}

func TestFlowDict_EndedAtMigrationAddsTheColumnToAnOlderTable(t *testing.T) {
	s := startClickHouse(t)
	s.must(t, "CREATE DATABASE IF NOT EXISTS flowlogs")
	older := strings.ReplaceAll(readText(t, filepath.Join(flowSQLDir, "01-endpoint-seen.sql")), "    ended_at   SimpleAggregateFunction(min, Nullable(DateTime)),\n", "")
	if strings.Contains(older, "ended_at   Simple") {
		t.Fatal("the older table definition still holds ended_at: the test cannot build it")
	}
	s.must(t, singleNode(older))
	s.must(t, singleNode(readText(t, filepath.Join(flowSQLDir, "migrations/002-endpoint-seen-ended-at.sql"))))
	got := strings.TrimSpace(s.must(t, "SELECT type FROM system.columns WHERE database = 'flowlogs' AND table = 'endpoint_seen' AND name = 'ended_at' FORMAT TSV"))
	if got != "SimpleAggregateFunction(min, Nullable(DateTime))" {
		t.Errorf("ended_at has type %q after the migration", got)
	}
	// The migration is safe to run twice.
	s.must(t, singleNode(readText(t, filepath.Join(flowSQLDir, "migrations/002-endpoint-seen-ended-at.sql"))))
	s.must(t, singleNode(readText(t, filepath.Join(flowSQLDir, "migrations/002-endpoint-seen-ended-at.rollback.sql"))))
	if got := strings.TrimSpace(s.must(t, "SELECT count() FROM system.columns WHERE database = 'flowlogs' AND table = 'endpoint_seen' AND name = 'ended_at' FORMAT TSV")); got != "0" {
		t.Errorf("the rollback left the column: %s", got)
	}
}

func TestFlowDict_PodObjectFixturesCarryTheAttributesTheViewReads(t *testing.T) {
	view := readText(t, filepath.Join(flowSQLDir, "05-endpoint-feed-pod-objects.sql"))
	for _, cfgAttr := range []string{"k8s.pod.ip", "k8s.pod.ips", "k8s.pod.start_time", "k8s.pod.node", "k8s.pod.owner.kind", "k8s.pod.owner.name"} {
		if !strings.Contains(view, "'"+cfgAttr+"'") {
			t.Errorf("05-endpoint-feed-pod-objects.sql does not read %s", cfgAttr)
		}
	}
	sample := readText(t, "../configs/k8s-cluster-pod-objects.yaml")
	for _, cfgAttr := range []string{"k8s.pod.ip", "k8s.pod.ips", "k8s.pod.start_time", "k8s.pod.node", "k8s.pod.owner.kind", "k8s.pod.owner.name"} {
		if !strings.Contains(sample, `attributes["`+cfgAttr+`"]`) {
			t.Errorf("the sample config does not set %s", cfgAttr)
		}
	}
	if _, err := os.Stat(podObjectFixtures); err != nil {
		t.Errorf("fixtures: %v", err)
	}
}
