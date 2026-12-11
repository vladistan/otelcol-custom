// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package awss3receiver

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	sqstypes "github.com/aws/aws-sdk-go-v2/service/sqs/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/confmap/confmaptest"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/receiver/receiverhelper"
	"go.opentelemetry.io/collector/receiver/receivertest"
	"go.uber.org/zap"

	"github.com/open-telemetry/opentelemetry-collector-contrib/receiver/awss3receiver/internal/metadata"
)

var objectTime = time.Date(2026, time.January, 1, 10, 30, 15, 0, time.UTC)

// timedS3 serves each object with a fixed last-modified time.
type timedS3 struct {
	mockS3ClientSQS
	modified map[string]time.Time
}

func (m *timedS3) GetObject(_ context.Context, params *s3.GetObjectInput, _ ...func(*s3.Options)) (*s3.GetObjectOutput, error) {
	out := &s3.GetObjectOutput{Body: io.NopCloser(bytes.NewReader([]byte("content of " + *params.Key)))}
	if t, ok := m.modified[*params.Key]; ok {
		out.LastModified = aws.Time(t)
	}
	return out, nil
}

func sqsEvent(t *testing.T, bucket string, keys ...string) *sqs.ReceiveMessageOutput {
	t.Helper()
	var ev s3EventNotification
	for _, k := range keys {
		ev.Records = append(ev.Records, s3EventRecord{
			EventSource: "aws:s3",
			EventName:   "ObjectCreated:Put",
			S3:          s3Data{Bucket: s3BucketData{Name: bucket}, Object: s3ObjectData{Key: k}},
		})
	}
	body, err := json.Marshal(ev)
	require.NoError(t, err)
	return &sqs.ReceiveMessageOutput{Messages: []sqstypes.Message{{
		Body:          aws.String(string(body)),
		ReceiptHandle: aws.String("receipt"),
	}}}
}

func TestObjectInfo_SQSReaderGivesEachObjectItsOwnBucketKeyAndTime(t *testing.T) {
	keyA := "AWSLogs/111122223333/vpcflowlogs/us-east-1/2026/01/01/a.log.gz"
	keyB := "AWSLogs/111122223333/vpcflowlogs/aws-region%3Dus-east-1/2026/01/01/b.log.gz"
	decodedB := "AWSLogs/111122223333/vpcflowlogs/aws-region=us-east-1/2026/01/01/b.log.gz"
	laterB := objectTime.Add(time.Hour)

	s3c := &timedS3{modified: map[string]time.Time{keyA: objectTime, decodedB: laterB}}
	sqsc := new(mockSQSClient)
	sqsc.On("ReceiveMessage", mock.Anything, mock.Anything).Return(sqsEvent(t, "example-flow-logs", keyA, keyB), nil).Once()
	sqsc.On("ReceiveMessage", mock.Anything, mock.Anything).Return(&sqs.ReceiveMessageOutput{}, nil)
	sqsc.On("DeleteMessage", mock.Anything, mock.Anything).Return(&sqs.DeleteMessageOutput{}, nil)

	reader := &s3SQSNotificationReader{
		logger: zap.NewNop(), s3Client: s3c, sqsClient: sqsc,
		queueURL: "queue", s3Bucket: "example-flow-logs",
		maxNumberOfMessages: 10, waitTimeSeconds: 20,
	}

	var got []objectInfo
	ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer cancel()
	_ = reader.readAll(ctx, "logs", func(ctx context.Context, key string, _ io.Reader) error {
		info, ok := objectInfoFrom(ctx)
		require.True(t, ok, "the callback context must carry the object info")
		assert.Equal(t, key, info.key)
		got = append(got, info)
		return nil
	})

	require.Len(t, got, 2)
	assert.Equal(t, objectInfo{bucket: "example-flow-logs", key: keyA, lastModified: objectTime}, got[0])
	assert.Equal(t, objectInfo{bucket: "example-flow-logs", key: decodedB, lastModified: laterB}, got[1])
}

func TestObjectInfo_SQSReaderWithoutObjectTimeLeavesItZero(t *testing.T) {
	key := "AWSLogs/111122223333/vpcflowlogs/us-east-1/2026/01/01/c.log.gz"
	s3c := &timedS3{modified: map[string]time.Time{}}
	sqsc := new(mockSQSClient)
	sqsc.On("ReceiveMessage", mock.Anything, mock.Anything).Return(sqsEvent(t, "example-flow-logs", key), nil).Once()
	sqsc.On("ReceiveMessage", mock.Anything, mock.Anything).Return(&sqs.ReceiveMessageOutput{}, nil)
	sqsc.On("DeleteMessage", mock.Anything, mock.Anything).Return(&sqs.DeleteMessageOutput{}, nil)
	reader := &s3SQSNotificationReader{
		logger: zap.NewNop(), s3Client: s3c, sqsClient: sqsc,
		queueURL: "queue", s3Bucket: "example-flow-logs",
		maxNumberOfMessages: 10, waitTimeSeconds: 20,
	}

	var got objectInfo
	ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer cancel()
	_ = reader.readAll(ctx, "logs", func(ctx context.Context, _ string, _ io.Reader) error {
		got, _ = objectInfoFrom(ctx)
		return nil
	})
	assert.Equal(t, objectInfo{bucket: "example-flow-logs", key: key}, got)
	assert.True(t, got.lastModified.IsZero())
}

func TestObjectInfo_TimeBasedReaderGivesBucketKeyAndTime(t *testing.T) {
	key := "year=2021/month=02/day=01/hour=17/minute=32/logs_1"
	reader := s3TimeBasedReader{
		listObjectsClient: mockListObjectsAPI(func(*s3.ListObjectsV2Input) ListObjectsV2Pager {
			return &mockListObjectsV2Pager{Pages: []*s3.ListObjectsV2Output{{
				Contents: []s3types.Object{{Key: &key}},
			}}}
		}),
		singleObjectClient: &mockSingleObjectAPI{
			getObjectFunc: func(context.Context, *s3.GetObjectInput, ...func(*s3.Options)) (*s3.GetObjectOutput, error) {
				return &s3.GetObjectOutput{
					Body:         io.NopCloser(bytes.NewReader([]byte("body"))),
					LastModified: aws.Time(objectTime),
				}, nil
			},
		},
		logger:                         zap.NewNop(),
		s3Bucket:                       "example-flow-logs",
		s3PartitionFormat:              s3PartitionFormatDefault,
		S3PartitionTimeLocation:        time.UTC,
		filePrefixIncludeTelemetryType: true,
		startTime:                      testTime,
		endTime:                        testTime.Add(time.Minute),
	}

	var got objectInfo
	err := reader.readTelemetryForTime(t.Context(), testTime, "logs", func(ctx context.Context, _ string, _ io.Reader) error {
		var ok bool
		got, ok = objectInfoFrom(ctx)
		require.True(t, ok)
		return nil
	})
	require.NoError(t, err)
	assert.Equal(t, objectInfo{bucket: "example-flow-logs", key: key, lastModified: objectTime}, got)
}

func twoResourceLogs() plog.Logs {
	ld := plog.NewLogs()
	for _, acct := range []string{"111122223333", "444455556666"} {
		rs := ld.ResourceLogs().AppendEmpty()
		rs.Resource().Attributes().PutStr("cloud.account.id", acct)
		rs.ScopeLogs().AppendEmpty().LogRecords().AppendEmpty().Body().SetStr("line")
	}
	return ld
}

func logsReceiverFor(t *testing.T, enabled bool, ld plog.Logs, sink *[]plog.Logs, mu *sync.Mutex) *awss3Receiver {
	t.Helper()
	obsrecv, err := receiverhelper.NewObsReport(receiverhelper.ObsReportSettings{
		ReceiverCreateSettings: receivertest.NewNopSettings(metadata.Type),
	})
	require.NoError(t, err)
	logsConsumer, err := consumer.NewLogs(func(_ context.Context, got plog.Logs) error {
		mu.Lock()
		defer mu.Unlock()
		*sink = append(*sink, got)
		return nil
	})
	require.NoError(t, err)
	return &awss3Receiver{
		logger:           zap.NewNop(),
		obsrecv:          obsrecv,
		objectAttributes: enabled,
		extensions: encodingExtensions{
			{extension: &unmarshalExtension{log: ld}, suffix: ".test"},
		},
		dataProcessor: &logsReceiver{consumer: logsConsumer},
	}
}

func TestObjectAttributes_LogsReceiver(t *testing.T) {
	info := objectInfo{
		bucket:       "example-flow-logs",
		key:          "AWSLogs/111122223333/vpcflowlogs/us-east-1/2026/01/01/a.test.gz",
		lastModified: objectTime,
	}
	tests := []struct {
		name    string
		enabled bool
		ctx     func(context.Context) context.Context
		key     string
		data    []byte
		want    map[string]string // nil: no aws.s3.* attribute at all
	}{
		{
			name:    "on: every resource gets bucket, original key and time",
			enabled: true,
			ctx:     func(ctx context.Context) context.Context { return withObjectInfo(ctx, info) },
			key:     "a.test",
			data:    []byte("x"),
			want: map[string]string{
				"aws.s3.bucket":        "example-flow-logs",
				"aws.s3.key":           info.key,
				"aws.s3.last_modified": "2026-01-01T10:30:15Z",
			},
		},
		{
			name:    "on, gzip object: the key keeps its .gz suffix",
			enabled: true,
			ctx:     func(ctx context.Context) context.Context { return withObjectInfo(ctx, info) },
			key:     "a.test.gz",
			data:    gzipCompress([]byte("x")),
			want: map[string]string{
				"aws.s3.bucket":        "example-flow-logs",
				"aws.s3.key":           info.key,
				"aws.s3.last_modified": "2026-01-01T10:30:15Z",
			},
		},
		{
			name:    "on, no object time: the time attribute is left out",
			enabled: true,
			ctx: func(ctx context.Context) context.Context {
				return withObjectInfo(ctx, objectInfo{bucket: info.bucket, key: info.key})
			},
			key:  "a.test",
			data: []byte("x"),
			want: map[string]string{"aws.s3.bucket": info.bucket, "aws.s3.key": info.key},
		},
		{
			name:    "off: nothing is added",
			enabled: false,
			ctx:     func(ctx context.Context) context.Context { return withObjectInfo(ctx, info) },
			key:     "a.test",
			data:    []byte("x"),
			want:    nil,
		},
		{
			name:    "on, context without object info: nothing is added",
			enabled: true,
			ctx:     func(ctx context.Context) context.Context { return ctx },
			key:     "a.test",
			data:    []byte("x"),
			want:    nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var (
				got []plog.Logs
				mu  sync.Mutex
			)
			r := logsReceiverFor(t, tt.enabled, twoResourceLogs(), &got, &mu)
			require.NoError(t, r.receive(tt.ctx(t.Context()), tt.key, bytes.NewReader(tt.data)))
			require.Len(t, got, 1)
			require.Equal(t, 2, got[0].ResourceLogs().Len())
			for i := range got[0].ResourceLogs().Len() {
				attrs := got[0].ResourceLogs().At(i).Resource().Attributes()
				for _, name := range []string{"aws.s3.bucket", "aws.s3.key", "aws.s3.last_modified"} {
					v, ok := attrs.Get(name)
					want, expected := tt.want[name]
					assert.Equal(t, expected, ok, "%s on resource %d", name, i)
					if expected {
						assert.Equal(t, want, v.Str(), "%s on resource %d", name, i)
					}
				}
				acct, ok := attrs.Get("cloud.account.id")
				require.True(t, ok, "the resource keeps its own attributes")
				assert.NotEmpty(t, acct.Str())
			}
		})
	}
}

func TestObjectAttributes_RedeliveryGivesTheSameAttributes(t *testing.T) {
	info := objectInfo{bucket: "example-flow-logs", key: "a.test", lastModified: objectTime}
	var (
		got []plog.Logs
		mu  sync.Mutex
	)
	r := logsReceiverFor(t, true, twoResourceLogs(), &got, &mu)
	require.NoError(t, r.receive(withObjectInfo(t.Context(), info), "a.test", bytes.NewReader([]byte("x"))))
	// A second delivery of the same object gives the same attributes.
	require.NoError(t, r.receive(withObjectInfo(t.Context(), info), "a.test", bytes.NewReader([]byte("x"))))
	require.Len(t, got, 2)
	a, _ := got[0].ResourceLogs().At(0).Resource().Attributes().Get("aws.s3.last_modified")
	b, _ := got[1].ResourceLogs().At(0).Resource().Attributes().Get("aws.s3.last_modified")
	assert.Equal(t, a.Str(), b.Str())
}

func TestObjectAttributes_Config(t *testing.T) {
	cm, err := confmaptest.LoadConf(filepath.Join("testdata", "config_object_attributes.yaml"))
	require.NoError(t, err)

	t.Run("default is off", func(t *testing.T) {
		cfg := createDefaultConfig().(*Config)
		assert.False(t, cfg.ObjectAttributes)
	})
	for name, want := range map[string]bool{"aws_s3/on": true, "aws_s3/off": false} {
		t.Run(name, func(t *testing.T) {
			cfg := createDefaultConfig().(*Config)
			sub, err := cm.Sub(name)
			require.NoError(t, err)
			require.NoError(t, sub.Unmarshal(cfg))
			assert.Equal(t, want, cfg.ObjectAttributes)
			require.NoError(t, cfg.Validate())
		})
	}
}

func TestObjectAttributes_ReceiverTakesTheOptionFromTheConfig(t *testing.T) {
	cfg := &Config{
		S3Downloader:     S3DownloaderConfig{S3Bucket: "example-flow-logs", Region: "us-east-1"},
		SQS:              &SQSConfig{QueueURL: "https://sqs.us-east-1.amazonaws.com/111122223333/q", Region: "us-east-1"},
		ObjectAttributes: true,
	}
	r, err := newAWSS3LogsReceiver(t.Context(), cfg, consumertest.NewNop(), receivertest.NewNopSettings(metadata.Type))
	require.NoError(t, err)
	assert.True(t, r.objectAttributes)

	cfg.ObjectAttributes = false
	r, err = newAWSS3LogsReceiver(t.Context(), cfg, consumertest.NewNop(), receivertest.NewNopSettings(metadata.Type))
	require.NoError(t, err)
	assert.False(t, r.objectAttributes)
}
