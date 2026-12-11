// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package smartreceiver

import (
	"fmt"
	"sync/atomic"

	"github.com/vladistan/otelcol-custom/receiver/smartdecode"
)

// inflight marks a device whose ioctl has not returned. A transport takes it before the ioctl, and the
// goroutine that issues the ioctl releases it when the call comes back, so a device that hangs holds
// one goroutine and is left alone until it answers, instead of leaking one goroutine per interval. A
// nil inflight never blocks.
type inflight struct{ busy atomic.Bool }

func (f *inflight) acquire() bool { return f == nil || f.busy.CompareAndSwap(false, true) }

func (f *inflight) release() {
	if f != nil {
		f.busy.Store(false)
	}
}

func (f *inflight) held() bool { return f != nil && f.busy.Load() }

// errStillRunning is what a transport returns for a device that has a command in the kernel.
func errStillRunning() error {
	return fmt.Errorf("%w: a command sent to the device earlier has not returned", smartdecode.ErrTimeout)
}
