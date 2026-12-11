// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package flowlogexporter

import (
	"context"
	"encoding/hex"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/config/configoptional"
	"go.opentelemetry.io/collector/exporter/exporterhelper"
)

// tokenLog records the deduplication tokens the exporter puts on its inserts, in the order of the batches.
type tokenLog struct {
	mu     sync.Mutex
	tokens []string
}

func (l *tokenLog) hook(ctx context.Context, token string) context.Context {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.tokens = append(l.tokens, token)
	return ctx
}

func (l *tokenLog) list() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.tokens...)
}

func awsFile(records ...map[string]any) cloudBatch {
	return cloudBatch{resource: awsResource(nil), records: records}
}

func gcpFile(records ...map[string]any) cloudBatch {
	return cloudBatch{resource: gcpResource(nil), records: records}
}

// bareGCP is a record of a flow whose decoder gave no GKE, instance or service details.
func bareGCP(uid string) map[string]any {
	rec := gcpRecord(map[string]any{"log.record.uid": uid})
	for k := range rec {
		if contains(k, ".gke.") || contains(k, ".instance.") || contains(k, ".google_service.") {
			delete(rec, k)
		}
	}
	return rec
}

func valueOf(b *fakeBatch, col string, rowIndex int) any {
	i := indexOf(columnsOf(b.query), col)
	if i < 0 {
		return nil
	}
	return b.rows[rowIndex][i]
}

func TestCloudExporter_AWSBatch_NamesNoNameColumnAndNoColumnOutsideTheTable(t *testing.T) {
	fake := &fakeConn{}
	r := started(t, cloudConfig(), fake)

	require.NoError(t, r.e.pushLogs(context.Background(),
		cloudLogs(awsFile(awsRecord(nil), awsDefaultRecord(), awsNoData("NODATA"), awsNoData("SKIPDATA")))))

	batches := fake.batchList()
	require.Len(t, batches, 1, "one file is one insert")
	cols := columnsOf(batches[0].query)
	for _, col := range wantNameColumns {
		assert.NotContains(t, cols, col)
	}
	assert.NotContains(t, cols, "loaded_at")
	for _, col := range cols {
		assert.Contains(t, ddlColumns(t), col)
	}
	assert.Len(t, batches[0].rows, 4)
	for _, row := range batches[0].rows {
		assert.Len(t, row, len(cols))
	}
	assert.Equal(t, map[string]int64{"": 4}, r.counter("otelcol_flowlog_rows_inserted"))
}

func TestCloudExporter_NoDataRows_AreWrittenWithEmptyAddresses(t *testing.T) {
	fake := &fakeConn{}
	r := started(t, cloudConfig(), fake)

	require.NoError(t, r.e.pushLogs(context.Background(), cloudLogs(awsFile(awsRecord(nil), awsNoData("NODATA")))))

	b := fake.batchList()[0]
	assert.Equal(t, "192.0.2.10", valueOf(b, "srcaddr", 0))
	assert.Equal(t, "", valueOf(b, "srcaddr", 1))
	assert.Equal(t, "", valueOf(b, "dstaddr", 1))
	assert.Equal(t, "NODATA", valueOf(b, "log_status", 1))
	assert.Empty(t, r.counter("otelcol_flowlog_rows_dropped"))
}

func TestCloudExporter_ARecordThatCannotBeMapped_IsSkippedCountedAndTheOthersAreWritten(t *testing.T) {
	fake := &fakeConn{}
	r := started(t, cloudConfig(), fake)
	broken := awsRecord(map[string]any{"aws.vpc.flow.srcaddr": nil, "aws.vpc.flow.pkt_srcaddr": nil})

	require.NoError(t, r.e.pushLogs(context.Background(), cloudLogs(awsFile(awsRecord(nil), broken, awsDefaultRecord()))))

	assert.Len(t, fake.batchList()[0].rows, 2)
	assert.Equal(t, map[string]int64{dropInvalid: 1}, r.counter("otelcol_flowlog_rows_dropped"))
	assert.Equal(t, map[string]int64{"": 2}, r.counter("otelcol_flowlog_rows_inserted"))
}

func TestCloudExporter_AFileOfOnlyUnmappableRecords_SendsNothing(t *testing.T) {
	fake := &fakeConn{}
	r := started(t, cloudConfig(), fake)

	require.NoError(t, r.e.pushLogs(context.Background(), cloudLogs(awsFile(awsRecord(map[string]any{"aws.vpc.flow.start": nil})))))

	assert.Empty(t, fake.batchList())
	assert.Equal(t, map[string]int64{dropInvalid: 1}, r.counter("otelcol_flowlog_rows_dropped"))
}

func TestCloudExporter_GCPRows_SplitByTheNameColumnsTheyFillSoNoRowGetsAnEmptyName(t *testing.T) {
	fake := &fakeConn{}
	r := started(t, cloudConfig(), fake)
	srcOnly := gcpRecord(map[string]any{"log.record.uid": "uid-0003"})
	for k := range srcOnly {
		if contains(k, ".destination.gke.") || contains(k, ".destination.instance.") || contains(k, ".destination.google_service.") {
			delete(srcOnly, k)
		}
	}

	require.NoError(t, r.e.pushLogs(context.Background(), cloudLogs(gcpFile(
		gcpRecord(map[string]any{"log.record.uid": "uid-0001"}), bareGCP("uid-0002"), srcOnly,
		gcpRecord(map[string]any{"log.record.uid": "uid-0004"}), bareGCP("uid-0005"),
	))))

	batches := fake.batchList()
	require.Len(t, batches, 3, "no names, source names only, all names")
	total := 0
	for _, b := range batches {
		cols := columnsOf(b.query)
		total += len(b.rows)
		for _, col := range wantNameColumns {
			i := indexOf(cols, col)
			if i < 0 {
				continue
			}
			for _, row := range b.rows {
				assert.NotEmpty(t, row[i], "a named name column holds a value in every row: "+col)
			}
		}
	}
	assert.Equal(t, 5, total)
	assert.Empty(t, namedColumns(batches[0]), "the rows with no names come first and name none")
	assert.Len(t, batches[0].rows, 2)
	assert.ElementsMatch(t, []string{"src_k8s_cluster", "src_k8s_namespace", "src_k8s_pod", "src_k8s_workload", "src_service", "src_instance"}, namedColumns(batches[1]))
	assert.ElementsMatch(t, wantNameColumns, namedColumns(batches[2]))
	assert.Equal(t, map[string]int64{"": 5}, r.counter("otelcol_flowlog_rows_inserted"))
}

func namedColumns(b *fakeBatch) []string {
	var out []string
	for _, col := range columnsOf(b.query) {
		if nameColumns[col] {
			out = append(out, col)
		}
	}
	return out
}

func TestCloudExporter_DedupToken_IsStablePerFileAndDiffersPerFileAndPerPart(t *testing.T) {
	push := func(ld ...cloudBatch) []string {
		log := &tokenLog{}
		r := started(t, cloudConfig(), &fakeConn{})
		r.e.withToken = log.hook
		require.NoError(t, r.e.pushLogs(context.Background(), cloudLogs(ld...)))
		return log.list()
	}
	file := awsFile(awsRecord(nil), awsDefaultRecord())

	first, again := push(file), push(file)

	require.Len(t, first, 1)
	assert.Equal(t, first, again, "a redelivered file gets the same token")
	_, err := hex.DecodeString(first[0])
	require.NoError(t, err)
	assert.Len(t, first[0], 64)

	other := cloudBatch{resource: awsResource(map[string]any{"aws.s3.key": "AWSLogs/aws-region=eu-example-1/example-0002.log.parquet"}), records: file.records}
	assert.NotEqual(t, first, push(other), "another file")
	reuploaded := cloudBatch{resource: awsResource(map[string]any{"aws.s3.last_modified": fixtureModified.Add(time.Hour).Format(time.RFC3339)}), records: file.records}
	assert.NotEqual(t, first, push(reuploaded), "the same key written again")

	parts := push(gcpFile(gcpRecord(nil), bareGCP("uid-0002")))
	require.Len(t, parts, 2)
	assert.NotEqual(t, parts[0], parts[1], "each insert of a file has its own token")
}

func TestCloudExporter_DedupToken_NetflowRowsGetNone(t *testing.T) {
	log := &tokenLog{}
	r := started(t, testConfig(), &fakeConn{})
	r.e.withToken = log.hook

	require.NoError(t, r.e.pushLogs(context.Background(), logsOf(flowAttrs(nil))))

	assert.Empty(t, log.list())
}

func TestCloudExporter_ARetryOfAnInsert_UsesTheSameToken(t *testing.T) {
	log := &tokenLog{}
	fake := &fakeConn{sendErr: errBoom}
	r := started(t, cloudConfig(), fake)
	r.e.withToken = log.hook

	_ = r.e.pushLogs(context.Background(), cloudLogs(awsFile(awsRecord(nil))))

	tokens := log.list()
	require.Greater(t, len(tokens), 1, "the insert was retried")
	for _, tok := range tokens {
		assert.Equal(t, tokens[0], tok)
	}
}

func TestCloudExporter_LoaderTableAndCollector_ComeFromTheConfig(t *testing.T) {
	cfg := cloudConfig()
	cfg.Table = "flow_log_parity"
	fake := &fakeConn{}
	r := started(t, cfg, fake)

	require.NoError(t, r.e.pushLogs(context.Background(), cloudLogs(awsFile(awsRecord(nil)), gcpFile(gcpRecord(nil)))))

	for _, b := range fake.batchList() {
		assert.Contains(t, b.query, "INSERT INTO `flowlogs`.`flow_log_parity` (")
		assert.Equal(t, "flowlog-cloud", valueOf(b, "loader", 0))
		assert.Equal(t, "gateway-0", valueOf(b, "collector", 0))
	}
	assert.NotEqual(t, createDefaultConfig().(*Config).Loader, cfg.Loader, "the cloud instance does not use the loader value of the netflow instance")
}

func TestCloudExporter_CloudAndNetflowInOneBatch_AreAllWritten(t *testing.T) {
	fake := &fakeConn{}
	r := started(t, cloudConfig(), fake)
	ld := cloudLogs(awsFile(awsRecord(nil)))
	logsOf(flowAttrs(nil)).ResourceLogs().MoveAndAppendTo(ld.ResourceLogs())

	require.NoError(t, r.e.pushLogs(context.Background(), ld))

	b := fake.batchList()
	require.Len(t, b, 2, "a cloud file and the netflow rows are separate inserts")
	assert.Equal(t, "aws", valueOf(b[0], "cloud", 0))
	assert.Equal(t, "onprem", valueOf(b[1], "cloud", 0))
}

func TestCloudExporter_AResourceOfAnotherProvider_TakesTheNetflowPath(t *testing.T) {
	fake := &fakeConn{}
	r := started(t, cloudConfig(), fake)
	ld := logsOf(flowAttrs(nil))
	require.NoError(t, ld.ResourceLogs().At(0).Resource().Attributes().FromRaw(map[string]any{"cloud.provider": "azure"}))

	require.NoError(t, r.e.pushLogs(context.Background(), ld))

	assert.Equal(t, "onprem", valueOf(fake.batchList()[0], "cloud", 0))
}

func TestCloudExporter_WithoutASendingQueue_AFailedInsertIsReturnedToTheCaller(t *testing.T) {
	cfg := cloudConfig()
	cfg.QueueSettings = configoptional.None[exporterhelper.QueueBatchConfig]()
	require.NoError(t, cfg.Validate())
	fake := &fakeConn{sendErr: errBoom}
	set, _, _ := rigSettings()
	exp, err := buildLogs(context.Background(), set, cfg, func(context.Context) (conn, error) { return fake, nil })
	require.NoError(t, err)
	require.NoError(t, exp.Start(context.Background(), componenttest.NewNopHost()))
	t.Cleanup(func() { _ = exp.Shutdown(context.Background()) })

	var got error
	require.Eventually(t, func() bool {
		got = exp.ConsumeLogs(context.Background(), cloudLogs(awsFile(awsRecord(nil))))
		return fake.sendCount() > 0
	}, 2*time.Second, time.Millisecond)

	require.Error(t, got, "the caller gets the failure, so it does not acknowledge the file")
	assert.Nil(t, cfg.QueueSettings.Get())
}
