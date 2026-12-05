// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package awss3receiver // import "github.com/open-telemetry/opentelemetry-collector-contrib/receiver/awss3receiver"

import (
	"context"
	"time"

	"go.opentelemetry.io/collector/pdata/plog"
)

// Resource attributes that object_attributes adds to every resource of a log file.
const (
	attrObjectBucket       = "aws.s3.bucket"
	attrObjectKey          = "aws.s3.key"
	attrObjectLastModified = "aws.s3.last_modified"
)

// objectInfo names the S3 object that a callback is processing. The readers
// put it in the context so the callback signature stays the upstream one.
type objectInfo struct {
	bucket       string
	key          string
	lastModified time.Time
}

type objectInfoKey struct{}

func withObjectInfo(ctx context.Context, info objectInfo) context.Context {
	return context.WithValue(ctx, objectInfoKey{}, info)
}

func objectInfoFrom(ctx context.Context) (objectInfo, bool) {
	info, ok := ctx.Value(objectInfoKey{}).(objectInfo)
	return info, ok
}

// setObjectAttributes adds the bucket, the key as stored and the object time
// (RFC 3339, UTC) to every resource. A zero time adds no time attribute.
func setObjectAttributes(logs plog.Logs, info objectInfo) {
	for i := range logs.ResourceLogs().Len() {
		attrs := logs.ResourceLogs().At(i).Resource().Attributes()
		attrs.PutStr(attrObjectBucket, info.bucket)
		attrs.PutStr(attrObjectKey, info.key)
		if !info.lastModified.IsZero() {
			attrs.PutStr(attrObjectLastModified, info.lastModified.UTC().Format(time.RFC3339))
		}
	}
}
