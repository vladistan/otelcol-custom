// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

//go:build freebsd

package smartreceiver

import (
	"fmt"
	"io"
	"os"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/vladistan/otelcol-custom/receiver/smartdecode"
)

// systemBus lists drives from /dev and reads SATA drives through the CAM pass-through. It runs no
// external command: the pass device of a drive comes from CAMGETPASSTHRU on /dev/xpt0, and every
// command is one CAMIOCOMMAND on the pass device.
type systemBus struct {
	devDir string
	list   func(dir string) ([]string, error)
	open   func(path string, flags int) (int, error)
	closeF func(fd int) error
	ioctl  camIoctlFunc

	// inflight holds one *inflight per device name; see the inflight type.
	inflight sync.Map
}

func (b *systemBus) inflightFor(name string) *inflight {
	v, _ := b.inflight.LoadOrStore(name, new(inflight))
	f, _ := v.(*inflight) // only *inflight values are stored
	return f
}

func newSystemBus() (bus, error) {
	return &systemBus{
		devDir: "/dev",
		list:   listNames,
		open:   func(path string, flags int) (int, error) { return unix.Open(path, flags, 0) },
		closeF: unix.Close,
		ioctl:  sysIoctl,
	}, nil
}

func listNames(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names, nil
}

func (b *systemBus) discover() ([]device, error) {
	names, err := b.list(b.devDir)
	if err != nil {
		return nil, fmt.Errorf("list %s: %w", b.devDir, err)
	}
	return camDevices(names), nil
}

type camFdCloser struct {
	fd     int
	closeF func(int) error
}

func (c camFdCloser) Close() error { return c.closeF(c.fd) }

// passPath asks /dev/xpt0 for the pass device of a drive and returns its path.
func (b *systemBus) passPath(periph string, unit uint32) (string, error) {
	xpt := b.devDir + "/xpt0"
	fd, err := b.open(xpt, unix.O_RDWR|unix.O_CLOEXEC)
	if err != nil {
		return "", fmt.Errorf("open %s: %w", xpt, camMapOpenErr(err))
	}
	defer func() { _ = b.closeF(fd) }()
	ccb := camBuildGetPassthru(periph, unit)
	if err := b.ioctl(fd, camIoctlGetPassthru, unsafe.Pointer(&ccb[0])); err != nil {
		return "", fmt.Errorf("CAMGETPASSTHRU: %w", camMapErr(err))
	}
	name, n, err := camParsePassthru(ccb)
	if err != nil {
		return "", fmt.Errorf("%w: %w", smartdecode.ErrUnsupported, err)
	}
	return fmt.Sprintf("%s/%s%d", b.devDir, name, n), nil
}

func (b *systemBus) openATA(name string, timeout time.Duration) (smartdecode.ATATransport, io.Closer, error) {
	periph, unit, ok := camPeriphUnit(name)
	if !ok || periph != "ada" {
		return nil, nil, fmt.Errorf("%w: %s is not an ATA drive", smartdecode.ErrUnsupported, name)
	}
	if b.inflightFor(name).held() {
		return nil, nil, errStillRunning()
	}
	pass, err := b.passPath(periph, unit)
	if err != nil {
		return nil, nil, err
	}
	fd, err := b.open(pass, unix.O_RDWR|unix.O_CLOEXEC)
	if err != nil {
		return nil, nil, fmt.Errorf("open %s: %w", pass, camMapOpenErr(err))
	}
	link := &camSysLink{fd: fd, ioctl: b.ioctl}
	return &camTransport{link: link, timeout: timeout, inflight: b.inflightFor(name)}, camFdCloser{fd, b.closeF}, nil
}

// openNVMe refuses: the receiver reads SATA drives only on FreeBSD.
func (b *systemBus) openNVMe(string, time.Duration) (smartdecode.NVMeTransport, io.Closer, error) {
	return nil, nil, errNVMeNotRead()
}
