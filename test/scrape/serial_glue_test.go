// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package scrape

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"

	"go.opentelemetry.io/collector/confmap"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/processor"
	"go.opentelemetry.io/collector/processor/processortest"

	"github.com/vladistan/otelcol-custom/processor/logrecombineprocessor"
	"github.com/vladistan/otelcol-custom/processor/logshapeprocessor"
)

const serialFixture = "../../processor/logrecombineprocessor/testdata/serial-fragments.jsonl"

type serialRow struct {
	Node string `json:"node"`
	UID  string `json:"uid"`
	Text string `json:"text"`
}

func loadSerialRows(t *testing.T) []serialRow {
	t.Helper()
	f, err := os.Open(serialFixture)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	var rows []serialRow
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 1<<20), 1<<20)
	for sc.Scan() {
		if strings.HasPrefix(sc.Text(), "#") {
			continue
		}
		var r serialRow
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
			t.Fatal(err)
		}
		rows = append(rows, r)
	}
	return rows
}

// glueFromReferenceConfig builds the processor from the logrecombine/serial block of scrape.yaml, read
// the way the collector reads it, so a wrong key or value fails here.
func glueFromReferenceConfig(t *testing.T, next consumer.Logs) processor.Logs {
	t.Helper()
	retrieved, err := confmap.NewRetrievedFromYAML(readFile(t, configsDir+"/scrape.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	conf, err := retrieved.AsConf()
	if err != nil {
		t.Fatal(err)
	}
	block, err := conf.Sub("processors::logrecombine/serial")
	if err != nil {
		t.Fatal(err)
	}
	factory := logrecombineprocessor.NewFactory()
	cfg := factory.CreateDefaultConfig()
	if err := block.Unmarshal(cfg); err != nil {
		t.Fatal(err)
	}
	if v, ok := cfg.(interface{ Validate() error }); !ok {
		t.Fatal("the processor config has no Validate")
	} else if err := v.Validate(); err != nil {
		t.Fatal(err)
	}
	p, err := factory.CreateLogs(context.Background(), processortest.NewNopSettings(factory.Type()), cfg, next)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func serialLogs(r serialRow) plog.Logs {
	ld := plog.NewLogs()
	rl := ld.ResourceLogs().AppendEmpty()
	rl.Resource().Attributes().PutStr("gcp.label.instance_id", r.Node)
	rec := rl.ScopeLogs().AppendEmpty().LogRecords().AppendEmpty()
	rec.Body().SetStr(r.Text)
	a := rec.Attributes()
	a.PutStr("cloud.resource_id", "serialconsole.googleapis.com/serial_port_1_output")
	a.PutStr("gcp.label.is_text_escaped", "true")
	a.PutStr("log.record.uid", r.UID)
	return ld
}

var shaLabels = regexp.MustCompile(`\[(\d+) sha256 labels\]`)

func TestSerialGlue_WrappedLinesReachLogshapeAsWholeLines(t *testing.T) {
	rows := loadSerialRows(t)
	if len(rows) == 0 {
		t.Fatal("no fixture rows")
	}
	shapeSink := &consumertest.LogsSink{}
	shapeFactory := logshapeprocessor.NewFactory()
	shape, err := shapeFactory.CreateLogs(context.Background(), processortest.NewNopSettings(shapeFactory.Type()), shapeFactory.CreateDefaultConfig(), shapeSink)
	if err != nil {
		t.Fatal(err)
	}
	// The glue feeds logshape, as the pipeline of scrape.yaml does.
	glue := glueFromReferenceConfig(t, shape)

	ctx := context.Background()
	if err := shape.Start(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if err := glue.Start(ctx, nil); err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if err := glue.ConsumeLogs(ctx, serialLogs(r)); err != nil {
			t.Fatal(err)
		}
	}
	if err := glue.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	if err := shape.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}

	var records []plog.LogRecord
	for _, ld := range shapeSink.AllLogs() {
		for i := range ld.ResourceLogs().Len() {
			scopes := ld.ResourceLogs().At(i).ScopeLogs()
			for j := range scopes.Len() {
				for k := range scopes.At(j).LogRecords().Len() {
					records = append(records, scopes.At(j).LogRecords().At(k))
				}
			}
		}
	}
	// 75 rows: 7 bare lines are dropped and the wrapped lines join, which leaves 48 records.
	if len(records) != 48 {
		t.Fatalf("got %d records, want 48", len(records))
	}
	var wholeLabelRuns, tagged, cutEnds int
	for _, rec := range records {
		body := rec.Body().Str()
		if strings.Contains(body, `sha256:`) && !strings.Contains(body, `\r\n`) {
			// a hash list that stays in a body must hold whole digests only
			for _, m := range regexp.MustCompile(`sha256:[0-9a-f]+`).FindAllString(body, -1) {
				// A digest that ends the body is where the console cut the line.
				if len(m) != len("sha256:")+64 {
					if strings.HasSuffix(body, m) {
						cutEnds++
						continue
					}
					t.Errorf("a cut digest reached the body: %q", m)
				}
			}
		}
		if m := shaLabels.FindStringSubmatch(body); m != nil && m[1] != "1" {
			wholeLabelRuns++
		}
		if _, ok := rec.Attributes().Get("process.pid"); ok {
			tagged++
		}
		if v, ok := rec.Attributes().Get("log.record.original"); ok && strings.Count(v.Str(), `\r\n`) > 1 {
			t.Errorf("log.record.original keeps an interior fragment end")
		}
	}
	// One fixture line has no continuation: the console cut it inside a digest.
	if cutEnds != 1 {
		t.Errorf("bodies ending in a cut digest = %d, want 1", cutEnds)
	}
	if wholeLabelRuns == 0 {
		t.Error("no record summarises its hash list: the joined line did not reach the serialconsole branch whole")
	}
	if tagged == 0 {
		t.Error("no tagged line was shaped with its process id")
	}
}

func TestSerialGlue_LongContainerdDumpIsOneContainerdRecord(t *testing.T) {
	shapeSink := &consumertest.LogsSink{}
	factory := logshapeprocessor.NewFactory()
	ctx := context.Background()
	shape, err := factory.CreateLogs(ctx, processortest.NewNopSettings(factory.Type()), factory.CreateDefaultConfig(), shapeSink)
	if err != nil {
		t.Fatal(err)
	}
	glue := glueFromReferenceConfig(t, shape)
	// Invented dump, wrapped twice at more than the glue's 515 characters.
	long := strings.Repeat("Field:demo ", 50)
	rows := []string{
		`2026-12-03T10:00:00+0000 node-a containerd[7]: IO:&TaskIO{` + long + `\r\n`,
		long + `\r\n`,
		`XXX_sizecache:0}\r\n`,
	}
	for _, text := range rows {
		if err := glue.ConsumeLogs(ctx, serialLogs(serialRow{Node: "node-a", Text: text})); err != nil {
			t.Fatal(err)
		}
	}
	if err := glue.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}

	if n := shapeSink.LogRecordCount(); n != 1 {
		t.Fatalf("records = %d, want 1", n)
	}
	rl := shapeSink.AllLogs()[0].ResourceLogs().At(0)
	service, _ := rl.Resource().Attributes().Get("service.name")
	severity := rl.ScopeLogs().At(0).LogRecords().At(0).SeverityText()
	if service.Str() != "containerd" || severity != "INFO" {
		t.Fatalf("service = %q severity = %q", service.Str(), severity)
	}
}

func TestGatewaySample_GluesSerialFragmentsBeforeLogshape(t *testing.T) {
	gateway := string(readFile(t, configsDir+"/gateway-logshape.yaml"))
	scrape := string(readFile(t, configsDir+"/scrape.yaml"))
	block := func(s string) string {
		_, rest, _ := strings.Cut(s, "\n  logrecombine/serial:\n")
		rules, _, _ := strings.Cut(rest, "max_timeout:")
		return rules
	}

	if block(gateway) == "" || block(gateway) != block(scrape) {
		t.Error("the gateway sample does not hold the glue rules of scrape.yaml")
	}
	if !strings.Contains(gateway, "logrecombine/serial, logshape") {
		t.Error("the glue does not run before logshape")
	}
}
