// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package macthermalreceiver

import "errors"

// errKeyMissing reports that the model has no such SMC key.
var errKeyMissing = errors.New("smc key not present on this model")

// smcValue is the raw answer for one SMC key: a four character type and its bytes.
type smcValue struct {
	Type  string
	Bytes []byte
}

// smcSource reads SMC keys. A missing key gives errKeyMissing; any other error
// means the source needs to be opened again.
type smcSource interface {
	Read(key string) (smcValue, error)
	Close() error
}

// smcOpener opens a source; it fails when the SMC service cannot be opened.
type smcOpener func() (smcSource, error)
