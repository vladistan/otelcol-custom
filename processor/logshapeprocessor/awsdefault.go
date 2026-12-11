// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package logshapeprocessor

import (
	"go.opentelemetry.io/collector/pdata/plog"
)

const accountAttr = "cloud.account.id"

// awsAccountSources are the log.source values that take the default account id.
var awsAccountSources = map[string]struct{}{
	"cloudtrail": {}, "elb": {}, "s3access": {}, "aws.lambda": {},
}

// defaultAccountID sets cloud.account.id on the resource to the configured default. It acts only when
// every record of the resource has an AWS source from the list and none carries an id, on the resource
// or on itself, so a record of another source never gets it. It runs before the branches, so the
// account alias applies to the default.
func (p *shapeProcessor) defaultAccountID(rl plog.ResourceLogs) {
	id := p.cfg.AWSDefaultAccountID
	if id == "" || stringAttr(rl.Resource().Attributes(), accountAttr) != "" {
		return
	}
	res, found := rl.Resource(), false
	for j := range rl.ScopeLogs().Len() {
		records := rl.ScopeLogs().At(j).LogRecords()
		for k := range records.Len() {
			lr := records.At(k)
			if _, ok := awsAccountSources[sourceOf(lr, res)]; !ok || stringAttr(lr.Attributes(), accountAttr) != "" {
				return
			}
			found = true
		}
	}
	if found {
		res.Attributes().PutStr(accountAttr, id)
	}
}
