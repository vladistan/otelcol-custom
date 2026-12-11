// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package smartreceiver

import (
	"errors"
	"fmt"
	"io/fs"
	"math"
	"runtime"
	"syscall"
	"time"

	"github.com/vladistan/otelcol-custom/receiver/smartdecode"
)

// camTimeoutGuard is how long past the command timeout the transport waits for an ioctl that the kernel
// did not end. Tests shorten it.
var camTimeoutGuard = 2 * time.Second

// camLink sends one request to one pass device. The FreeBSD build sends it with CAMIOCOMMAND; tests give
// a fake that plays the kernel and the drive. The link puts the address of data in the request, sends it
// and returns when the kernel has answered; the answer is in the request and in data.
type camLink interface {
	send(ccb, data []byte) error
}

// camTransport sends allow-listed ATA commands to one drive through the CAM pass-through, one request
// per command.
type camTransport struct {
	link    camLink
	timeout time.Duration
	// inflight is shared by every transport opened for the same device; nil in tests that do not need it.
	inflight *inflight
}

// ATA implements smartdecode.ATATransport. The allow list is checked here, and the request is checked
// again before it reaches the link, so no caller can send another command through this type.
func (t *camTransport) ATA(cmd smartdecode.ATACommand) (smartdecode.ATAResult, error) {
	ms := t.timeout.Milliseconds()
	ccb, err := camBuildATA(cmd, uint32(min(max(ms, 1), math.MaxUint32)))
	if err != nil {
		return smartdecode.ATAResult{}, err
	}
	if err := camVerifyATA(ccb); err != nil {
		return smartdecode.ATAResult{}, err
	}
	data := make([]byte, cmd.DataLen)

	if !t.inflight.acquire() {
		return smartdecode.ATAResult{}, errStillRunning()
	}
	done := make(chan error, 1)
	go func() {
		err := t.link.send(ccb, data)
		// The goroutine owns the buffers until the ioctl returns, also after the caller gave up.
		runtime.KeepAlive(ccb)
		runtime.KeepAlive(data)
		t.inflight.release()
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			return smartdecode.ATAResult{}, camMapErr(err)
		}
	case <-time.After(t.timeout + camTimeoutGuard):
		return smartdecode.ATAResult{}, fmt.Errorf("%w: CAMIOCOMMAND did not return", smartdecode.ErrTimeout)
	}
	return camParseATA(ccb, data, cmd)
}

// camMapErr turns the error of an ioctl into the decoder errors callers match on.
func camMapErr(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, syscall.EPERM), errors.Is(err, syscall.EACCES), errors.Is(err, fs.ErrPermission):
		return fmt.Errorf("%w: %v", smartdecode.ErrPermission, err)
	case errors.Is(err, syscall.ETIMEDOUT):
		return fmt.Errorf("%w: %v", smartdecode.ErrTimeout, err)
	case errors.Is(err, syscall.ENOTTY), errors.Is(err, syscall.EINVAL), errors.Is(err, syscall.ENODEV),
		errors.Is(err, syscall.ENXIO), errors.Is(err, syscall.EOPNOTSUPP):
		return fmt.Errorf("%w: %v", smartdecode.ErrUnsupported, err)
	}
	return err
}

// camMapOpenErr maps the error of opening a device file. A refusal here is a missing file permission, not
// a missing capability: the process needs access to the file before the ioctl is tried.
func camMapOpenErr(err error) error {
	if errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EACCES) || errors.Is(err, fs.ErrPermission) {
		return fmt.Errorf("%w: %w: %v", smartdecode.ErrFileAccess, smartdecode.ErrPermission, err)
	}
	return camMapErr(err)
}
