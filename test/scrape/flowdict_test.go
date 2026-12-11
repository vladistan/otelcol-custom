// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package scrape

import (
	"flag"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

var updateFlowDict = flag.Bool("update-flowdict", false, "rewrite the flow dictionary golden files")

const (
	flowSQLDir  = "../../sql/flowlogs"
	flowDictDir = "testdata/flowdict"
)

// chServer is a throwaway ClickHouse server started from the local binary.
type chServer struct {
	bin  string
	port int
}

func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("free port: %v", err)
	}
	defer func() { _ = l.Close() }()
	return l.Addr().(*net.TCPAddr).Port
}

func startClickHouse(t *testing.T) *chServer {
	t.Helper()
	bin, err := exec.LookPath("clickhouse")
	if err != nil {
		t.Skip("the clickhouse binary is not installed: the flow dictionary test needs it")
	}
	dir := t.TempDir()
	tcp, httpPort := freePort(t), freePort(t)
	cfg := fmt.Sprintf(`<clickhouse>
  <logger><level>warning</level><console>1</console></logger>
  <path>%[1]s/data/</path>
  <tmp_path>%[1]s/tmp/</tmp_path>
  <user_files_path>%[1]s/files/</user_files_path>
  <listen_host>127.0.0.1</listen_host>
  <tcp_port>%[2]d</tcp_port>
  <http_port>%[3]d</http_port>
  <timezone>UTC</timezone>
  <mark_cache_size>134217728</mark_cache_size>
  <dictionaries_lazy_load>0</dictionaries_lazy_load>
  <user_directories>
    <users_xml><path>%[1]s/users.xml</path></users_xml>
    <local_directory><path>%[1]s/access/</path></local_directory>
  </user_directories>
</clickhouse>`, dir, tcp, httpPort)
	users := `<clickhouse>
  <profiles><default/></profiles>
  <quotas><default/></quotas>
  <users><default><password></password><networks><ip>127.0.0.1</ip></networks>
    <profile>default</profile><quota>default</quota><access_management>1</access_management></default></users>
</clickhouse>`
	for name, body := range map[string]string{"config.xml": cfg, "users.xml": users} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	logFile, err := os.Create(filepath.Join(dir, "server.log"))
	if err != nil {
		t.Fatalf("server log: %v", err)
	}
	cmd := exec.Command(bin, "server", "--config-file="+filepath.Join(dir, "config.xml"))
	cmd.Stdout, cmd.Stderr = logFile, logFile
	if err := cmd.Start(); err != nil {
		t.Fatalf("start server: %v", err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
		_ = logFile.Close()
	})
	s := &chServer{bin: bin, port: tcp}
	deadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := s.run("SELECT 1"); err == nil {
			return s
		}
		time.Sleep(500 * time.Millisecond)
	}
	logs, _ := os.ReadFile(filepath.Join(dir, "server.log"))
	t.Fatalf("server did not start: %.2000s", logs)
	return nil
}

func (s *chServer) run(sql string) (string, error) {
	cmd := exec.Command(s.bin, "client", "--port", fmt.Sprint(s.port), "--multiquery")
	cmd.Stdin = strings.NewReader(sql)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (s *chServer) must(t *testing.T, sql string) string {
	t.Helper()
	out, err := s.run(sql)
	if err != nil {
		head := sql
		if len(head) > 600 {
			head = head[:600]
		}
		t.Fatalf("clickhouse: %v\n%s\n--- sql ---\n%s", err, out, head)
	}
	return out
}

// singleNode turns the cluster DDL into DDL a single server accepts.
func singleNode(sql string) string {
	sql = strings.ReplaceAll(sql, " ON CLUSTER default", "")
	return strings.ReplaceAll(sql, "ReplicatedAggregatingMergeTree", "AggregatingMergeTree")
}

func readText(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(b)
}

// pod is one workload seen in the logs; offsets are seconds from the anchor.
type pod struct {
	cloud, ip, uid, name, node, workload, service, cluster, ns string
	start                                                      *int
	first, last                                                int
}

type host struct {
	cloud, id, name, ips string
	first, last          int
}

type flow struct {
	label, cloud, src, dst string
	at                     int
}

func ptr(v int) *int { return &v }

func logRow(anchor int64, offset int, attrs map[string]string) string {
	var kv []string
	for k, v := range attrs {
		kv = append(kv, fmt.Sprintf("'%s','%s'", k, v))
	}
	return fmt.Sprintf("INSERT INTO default.otel_logs (Timestamp, ResourceAttributes) VALUES (toDateTime64(%d, 9), map(%s));\n",
		anchor+int64(offset), strings.Join(kv, ","))
}

func (p pod) rows(anchor int64) string {
	attrs := map[string]string{
		"k8s.pod.ip": p.ip, "k8s.pod.uid": p.uid, "k8s.pod.name": p.name, "k8s.node.name": p.node,
		"k8s.cluster.name": p.cluster, "k8s.namespace.name": p.ns, "service.name": p.service,
	}
	if p.workload != "" {
		attrs["k8s.deployment.name"] = p.workload
	}
	if p.cloud != "" {
		attrs["cloud.provider"] = p.cloud
	}
	if p.start != nil {
		attrs["k8s.pod.start_time"] = time.Unix(anchor+int64(*p.start), 0).UTC().Format(time.RFC3339)
	}
	return logRow(anchor, p.first, attrs) + logRow(anchor, p.last, attrs)
}

func (h host) rows(anchor int64) string {
	attrs := map[string]string{"host.id": h.id, "host.name": h.name, "host.ip": h.ips, "cloud.provider": h.cloud}
	return logRow(anchor, h.first, attrs) + logRow(anchor, h.last, attrs)
}

const (
	min10 = 600
	hour  = 3600
)

func flowFixtures() ([]pod, []host, []flow) {
	pods := []pod{
		// An address reused by two pods; the second starts just after the first stops.
		{"aws", "192.0.2.10", "ua", "pod-a", "node-1", "deploy-a", "svc-a", "cluster-a", "ns-1", ptr(-5 * hour), -5*hour + 10, -3 * hour},
		{"aws", "192.0.2.10", "ub", "pod-b", "node-1", "deploy-b", "svc-b", "cluster-a", "ns-1", ptr(-3*hour + 10), -3*hour + 20, -1 * hour},
		// A pod running for 20 hours: its range stays open.
		{"aws", "192.0.2.11", "uc", "pod-c", "node-2", "deploy-c", "svc-c", "cluster-a", "ns-2", ptr(-20 * hour), -20*hour + 60, -60},
		// A pod that ended 14 hours ago: its range is older than the history.
		{"aws", "192.0.2.12", "ud", "pod-d", "node-2", "deploy-d", "svc-d", "cluster-a", "ns-2", ptr(-16 * hour), -16 * hour, -14 * hour},
		// The same address in another cloud.
		{"gcp", "192.0.2.10", "ug", "pod-g", "node-9", "deploy-g", "svc-g", "cluster-g", "ns-g", ptr(-4 * hour), -4 * hour, -2 * hour},
		// Three host-network pods share one node address; a pod of another node follows.
		{"aws", "192.0.2.20", "ux1", "ds-x", "node-1", "", "svc-x", "cluster-a", "kube-system", ptr(-6 * hour), -6 * hour, -4 * hour},
		{"aws", "192.0.2.20", "ux2", "ds-y", "node-1", "", "svc-y", "cluster-a", "kube-system", ptr(-6 * hour), -6*hour + 60, -4 * hour},
		{"aws", "192.0.2.20", "ux3", "ds-z", "node-1", "", "svc-z", "cluster-a", "kube-system", ptr(-6 * hour), -6*hour + 120, -4*hour - 60},
		{"aws", "192.0.2.20", "ux4", "ds-w", "node-2", "", "svc-w", "cluster-a", "kube-system", ptr(-3 * hour), -3 * hour, -60},
		// No cloud attribute: an on-premises pod.
		{"", "203.0.113.5", "uo", "pod-o", "node-5", "deploy-o", "svc-o", "cluster-o", "ns-o", ptr(-2 * hour), -2 * hour, -60},
	}
	hosts := []host{
		{"aws", "h-1", "host-1", `["198.51.100.7","2001:db8::7","fe80::1","127.0.0.1"]`, -3 * hour, -60},
	}
	flows := []flow{
		{"s1-in-a", "aws", "192.0.2.10", "198.51.100.99", -4 * hour},
		{"s1-before-boundary", "aws", "192.0.2.10", "198.51.100.99", -3*hour + 9},
		{"s1-at-boundary", "aws", "192.0.2.10", "198.51.100.99", -3*hour + 10},
		{"s1-in-b", "aws", "192.0.2.10", "198.51.100.99", -90 * 60},
		{"s1-after-b", "aws", "192.0.2.10", "198.51.100.99", -30 * 60},
		{"s1-before-all", "aws", "192.0.2.10", "198.51.100.99", -6 * hour},
		{"s2-open-13h", "aws", "192.0.2.11", "198.51.100.99", -13 * hour},
		{"s2-before-start", "aws", "192.0.2.11", "198.51.100.99", -21 * hour},
		{"s2-recent", "aws", "192.0.2.11", "198.51.100.99", -5 * 60},
		{"s3-old-range", "aws", "192.0.2.12", "198.51.100.99", -15 * hour},
		{"s4-gcp-same-address", "gcp", "192.0.2.10", "198.51.100.99", -3 * hour},
		{"s4-aws-same-address", "aws", "192.0.2.10", "198.51.100.99", -3 * hour},
		{"s4-gcp-after", "gcp", "192.0.2.10", "198.51.100.99", -30 * 60},
		{"s5-node-1", "aws", "192.0.2.20", "198.51.100.99", -5 * hour},
		{"s5-gap", "aws", "192.0.2.20", "198.51.100.99", -3*hour - 30*60},
		{"s5-node-2", "aws", "192.0.2.20", "198.51.100.99", -2 * hour},
		{"s6-onprem", "onprem", "203.0.113.5", "198.51.100.99", -1 * hour},
		{"s6-aws-same-address", "aws", "203.0.113.5", "198.51.100.99", -1 * hour},
		{"s7-host-v4", "aws", "198.51.100.7", "198.51.100.99", -1 * hour},
		{"s7-host-v6", "aws", "2001:db8::7", "198.51.100.99", -1 * hour},
		{"s7-link-local", "aws", "fe80::1", "198.51.100.99", -1 * hour},
		{"s8-both-sides", "aws", "192.0.2.10", "192.0.2.11", -4 * hour},
	}
	return pods, hosts, flows
}

const flowColumns = "label, cloud, srcaddr, dstaddr, start_time"

func (f flow) values(anchor int64) string {
	return fmt.Sprintf("('%s','%s','%s','%s',toDateTime(%d))", f.label, f.cloud, f.src, f.dst, anchor+int64(f.at))
}

const nameExpr = "dictGetOrDefault('flowlogs.endpoint_dict', 'pod', ('gcp', srcaddr), start_time, '')"

// loaderRows inserts flows the way a loader that names the columns does:
// the name from the source is kept, an empty one is filled.
func loaderRows(anchor int64) string {
	at := anchor - 3*hour
	return fmt.Sprintf(`INSERT INTO flowlogs.flow_log (%[1]s, src_k8s_pod)
SELECT label, cloud, srcaddr, dstaddr, start_time, if(given != '', given, %[2]s)
FROM (SELECT 'loader-given' AS label, 'gcp' AS cloud, '192.0.2.10' AS srcaddr, '198.51.100.99' AS dstaddr, toDateTime(%[3]d) AS start_time, 'given-pod' AS given
      UNION ALL SELECT 'loader-empty', 'gcp', '192.0.2.10', '198.51.100.99', toDateTime(%[3]d), '');
INSERT INTO flowlogs.flow_log (%[1]s, src_k8s_pod)
VALUES ('plain-empty-string', 'aws', '192.0.2.10', '198.51.100.99', toDateTime(%[4]d), '');
`, flowColumns, nameExpr, at, anchor-4*hour)
}

const (
	flowSelect = `SELECT label, src_k8s_cluster, src_k8s_namespace, src_k8s_pod, src_k8s_workload, src_service, src_instance, dst_k8s_pod, dst_instance, 'end'
FROM flowlogs.flow_log ORDER BY label FORMAT TSV`
	rangeSelect = `SELECT cloud, addr, toUnixTimestamp(valid_from) - %[1]d, ifNull(toString(toUnixTimestamp(valid_to) - %[1]d), '\N'), pod, workload, service, instance, 'end'
FROM flowlogs.endpoint_range_v ORDER BY cloud, addr, valid_from, instance FORMAT TSV`
)

func compareGolden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join(flowDictDir, name)
	if *updateFlowDict {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
		return
	}
	if want := readText(t, path); want != got {
		t.Errorf("%s differs\n--- want ---\n%s--- got ---\n%s", name, want, got)
	}
}

func TestFlowDict_RangesAndEnrichment(t *testing.T) {
	s := startClickHouse(t)
	anchor := time.Now().UTC().Unix()
	s.must(t, readText(t, filepath.Join(flowDictDir, "tables.sql")))
	for _, f := range []string{"00-reader-account", "01-endpoint-seen", "02-endpoint-feeds", "03-endpoint-range-view", "04-endpoint-dict"} {
		s.must(t, singleNode(readText(t, filepath.Join(flowSQLDir, f+".sql"))))
	}

	pods, hosts, flows := flowFixtures()
	var logs strings.Builder
	for _, p := range pods {
		logs.WriteString(p.rows(anchor))
	}
	for _, h := range hosts {
		logs.WriteString(h.rows(anchor))
	}
	s.must(t, logs.String())
	s.must(t, "SYSTEM RELOAD DICTIONARY flowlogs.endpoint_dict")

	compareGolden(t, "ranges.tsv", s.must(t, fmt.Sprintf(rangeSelect, anchor)))

	s.must(t, singleNode(readText(t, filepath.Join(flowSQLDir, "migrations/001-flow-log-name-defaults.sql"))))
	var vals []string
	for _, f := range flows {
		vals = append(vals, f.values(anchor))
	}
	s.must(t, fmt.Sprintf("INSERT INTO flowlogs.flow_log (%s) VALUES %s;\n", flowColumns, strings.Join(vals, ",")))
	s.must(t, loaderRows(anchor))
	compareGolden(t, "enriched.tsv", s.must(t, flowSelect))
}

func TestFlowDict_ReloadAndRollback(t *testing.T) {
	s := startClickHouse(t)
	anchor := time.Now().UTC().Unix()
	s.must(t, readText(t, filepath.Join(flowDictDir, "tables.sql")))
	for _, f := range []string{"01-endpoint-seen", "02-endpoint-feeds", "00-reader-account", "03-endpoint-range-view", "04-endpoint-dict"} {
		s.must(t, singleNode(readText(t, filepath.Join(flowSQLDir, f+".sql"))))
	}
	s.must(t, singleNode(readText(t, filepath.Join(flowSQLDir, "migrations/001-flow-log-name-defaults.sql"))))
	late := pod{"aws", "192.0.2.30", "ul", "pod-late", "node-3", "deploy-l", "svc-l", "cluster-a", "ns-3", ptr(-120), -100, -60}
	s.must(t, late.rows(anchor))
	s.must(t, "SYSTEM RELOAD DICTIONARY flowlogs.endpoint_dict")
	insert := fmt.Sprintf("INSERT INTO flowlogs.flow_log (%s) VALUES ('late','aws','192.0.2.30','198.51.100.99',toDateTime(%d));\n", flowColumns, anchor-30)
	s.must(t, insert)
	if got := strings.TrimSpace(s.must(t, "SELECT src_k8s_pod, src_instance FROM flowlogs.flow_log WHERE label = 'late' FORMAT TSV")); got != "pod-late\tnode-3" {
		t.Errorf("after reload: got %q", got)
	}
	s.must(t, singleNode(readText(t, filepath.Join(flowSQLDir, "migrations/001-flow-log-name-defaults.rollback.sql"))))
	s.must(t, strings.Replace(insert, "'late'", "'after-rollback'", 1))
	if got := strings.TrimSpace(s.must(t, "SELECT src_k8s_pod FROM flowlogs.flow_log WHERE label = 'after-rollback' FORMAT TSV")); got != "" {
		t.Errorf("after rollback the column must default to empty, got %q", got)
	}
	if got := strings.TrimSpace(s.must(t, "SELECT src_k8s_pod FROM flowlogs.flow_log WHERE label = 'late' FORMAT TSV")); got != "pod-late" {
		t.Errorf("a stored row must keep its name after rollback, got %q", got)
	}
}

func TestFlowDict_NoRepairJobRedisOrSnapshot(t *testing.T) {
	banned := regexp.MustCompile(`(?i)redis|snapshot|ALTER\s+TABLE\s+\S+\s+UPDATE|MATERIALIZE\s+COLUMN|OPTIMIZE`)
	var files []string
	for _, pattern := range []string{
		flowSQLDir + "/*.sql", flowSQLDir + "/migrations/*.sql",
		"../../exporter/flowlogexporter/*.go", "../../exporter/flowlogexporter/go.mod",
	} {
		m, err := filepath.Glob(pattern)
		if err != nil || len(m) == 0 {
			t.Fatalf("no files for %s", pattern)
		}
		files = append(files, m...)
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		if loc := banned.FindStringIndex(readText(t, f)); loc != nil {
			t.Errorf("%s: found %q (the enrichment has no repair job, Redis client or collector snapshot)", f, readText(t, f)[loc[0]:loc[1]])
		}
	}
}

func TestFlowDict_DocsNameBothFeedsAndTheInsertRule(t *testing.T) {
	doc := readText(t, "../../docs/flow-enrichment.md")
	for _, want := range []string{"pod feed", "host feed", "12 hours", "start time", "omit the name columns", "code 107", "0.3.21"} {
		if !strings.Contains(doc, want) {
			t.Errorf("docs/flow-enrichment.md does not mention %q", want)
		}
	}
	for _, col := range []string{"src_k8s_cluster", "src_k8s_namespace", "src_k8s_pod", "src_k8s_workload", "dst_k8s_cluster", "dst_k8s_namespace", "dst_k8s_pod", "dst_k8s_workload", "src_service", "dst_service", "src_instance", "dst_instance"} {
		if !strings.Contains(doc, col) {
			t.Errorf("docs/flow-enrichment.md does not list column %s", col)
		}
	}
}
