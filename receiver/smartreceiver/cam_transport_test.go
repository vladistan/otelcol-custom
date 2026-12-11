// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package smartreceiver

import (
	"encoding/binary"
	"errors"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vladistan/otelcol-custom/receiver/smartdecode"
	"github.com/vladistan/otelcol-custom/receiver/smartdecode/smarttest"
)

// camStatus values of the CAM status field.
const (
	statusCmp         = 0x01
	statusDevNotThere = 0x08
	statusSelTimeout  = 0x0A
	statusCmdTimeout  = 0x0B
	statusATAError    = 0x1C
)

// fakeCAM stands in for the pass device: it decodes the request the transport sends, lets a fake SATA
// drive answer, and writes the answer into the request the way the kernel does.
type fakeCAM struct {
	drive smartdecode.ATATransport

	mu       sync.Mutex
	calls    int
	sent     []smartdecode.ATACommand
	requests [][]byte

	// camStatus replaces the CAM status of every answer when set; ataStatus and errReg set the ATA
	// status and error registers.
	camStatus uint32
	ataStatus uint8
	errReg    uint8
	// resid is the number of bytes of the transfer the drive did not send.
	resid uint32
	// err is returned by the ioctl.
	err error
	// block holds the ioctl until it is closed.
	block chan struct{}
}

func (f *fakeCAM) send(ccb, data []byte) error {
	f.mu.Lock()
	f.calls++
	f.requests = append(f.requests, append([]byte(nil), ccb...))
	f.mu.Unlock()
	if f.block != nil {
		<-f.block
	}
	if f.err != nil {
		return f.err
	}
	cmd, ok := camDecodeATA(ccb)
	if !ok {
		return errors.New("the fake drive cannot read the request")
	}
	f.mu.Lock()
	f.sent = append(f.sent, cmd)
	f.mu.Unlock()
	res, err := f.drive.ATA(cmd)
	status := uint32(statusCmp)
	if err != nil {
		status = statusATAError
	}
	if f.camStatus != 0 {
		status = f.camStatus
	}
	binary.LittleEndian.PutUint32(ccb[camOffStatus:], status)
	copy(data, res.Data)
	binary.LittleEndian.PutUint32(ccb[camOffResid:], uint32(cmd.DataLen-len(res.Data))+f.resid)
	r := camATARes{
		status:      f.ataStatus,
		errReg:      f.errReg,
		lbaLow:      res.Registers.LBALow,
		lbaMid:      res.Registers.LBAMid,
		lbaHigh:     res.Registers.LBAHigh,
		device:      res.Registers.Device,
		sectorCount: res.Registers.SectorCount,
	}
	putATARes(ccb, r)
	return nil
}

func (f *fakeCAM) sentCommands() []uint8 {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []uint8
	for _, c := range f.sent {
		if c.Command == 0xB0 {
			out = append(out, c.Features)
		} else {
			out = append(out, c.Command)
		}
	}
	return out
}

// putATARes writes the result registers the kernel returns in a request.
func putATARes(ccb []byte, r camATARes) {
	ccb[camOffATARes+int(unsafe.Offsetof(r.status))] = r.status
	ccb[camOffATARes+int(unsafe.Offsetof(r.errReg))] = r.errReg
	ccb[camOffATARes+int(unsafe.Offsetof(r.lbaLow))] = r.lbaLow
	ccb[camOffATARes+int(unsafe.Offsetof(r.lbaMid))] = r.lbaMid
	ccb[camOffATARes+int(unsafe.Offsetof(r.lbaHigh))] = r.lbaHigh
	ccb[camOffATARes+int(unsafe.Offsetof(r.device))] = r.device
	ccb[camOffATARes+int(unsafe.Offsetof(r.sectorCount))] = r.sectorCount
}

func newCAM(drive smartdecode.ATATransport) (*camTransport, *fakeCAM) {
	f := &fakeCAM{drive: drive}
	return &camTransport{link: f, timeout: time.Second}, f
}

func TestCAM_ReadATAGivesWhatTheDriveAnswersThroughTheRequestAndTheResult(t *testing.T) {
	direct := smarttest.HealthyATA("EXAMPLE-SN-0001")
	want, err := smartdecode.ReadATA(direct, smartdecode.ATAOptions{SkipIfStandby: true})
	require.NoError(t, err)
	tr, f := newCAM(smarttest.HealthyATA("EXAMPLE-SN-0001"))

	got, err := smartdecode.ReadATA(tr, smartdecode.ATAOptions{SkipIfStandby: true})

	require.NoError(t, err)
	assert.Equal(t, want, got)
	assert.Equal(t, []uint8{0xE5, 0xEC, 0xD0, 0xD1, 0xDA}, f.sentCommands(), "power mode first, then the reads, no log read")
	assert.Equal(t, "EXAMPLE-SN-0001", got.Identify.Serial)
}

func TestCAM_AStandbyDriveGetsCheckPowerModeAndNoSmartCommand(t *testing.T) {
	d := smarttest.HealthyATA("EXAMPLE-SN-0001")
	d.PowerMode = 0x00
	tr, f := newCAM(d)

	_, err := smartdecode.ReadATA(tr, smartdecode.ATAOptions{SkipIfStandby: true})

	assert.ErrorIs(t, err, smartdecode.ErrStandby)
	assert.Equal(t, []uint8{0xE5}, f.sentCommands())
	assert.Equal(t, []uint8{0xE5}, d.Commands(), "the drive saw nothing else")
}

func TestCAM_PowerModeAllowListDecidesWhetherASmartCommandReachesTheDrive(t *testing.T) {
	for _, tc := range []struct {
		name      string
		powerMode uint8
		wantErr   error
	}{
		{name: "standby 0x00", powerMode: 0x00, wantErr: smartdecode.ErrStandby},
		{name: "standby 0x01", powerMode: 0x01, wantErr: smartdecode.ErrStandby},
		{name: "NV cache spun down 0x40", powerMode: 0x40, wantErr: smartdecode.ErrStandby},
		{name: "unknown 0x7E", powerMode: 0x7E, wantErr: smartdecode.ErrPowerModeUnknown},
		{name: "NV cache spun up 0x41", powerMode: 0x41},
		{name: "idle 0x80", powerMode: 0x80},
		{name: "idle_c 0x83", powerMode: 0x83},
		{name: "active or idle 0xFF", powerMode: 0xFF},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := smarttest.HealthyATA("EXAMPLE-SN-0001")
			d.PowerMode = tc.powerMode
			tr, f := newCAM(d)

			_, err := smartdecode.ReadATA(tr, smartdecode.ATAOptions{SkipIfStandby: true})

			if tc.wantErr == nil {
				require.NoError(t, err)
				assert.Equal(t, []uint8{0xE5, 0xEC, 0xD0, 0xD1, 0xDA}, f.sentCommands())
				return
			}
			assert.ErrorIs(t, err, tc.wantErr)
			assert.Equal(t, []uint8{0xE5}, f.sentCommands(), "only CHECK POWER MODE reached the ioctl")
			assert.Equal(t, []uint8{0xE5}, d.Commands(), "the drive saw nothing else")
		})
	}
}

func TestCAM_AStandbyDriveIsReadWhenSkipIfStandbyIsOff(t *testing.T) {
	d := smarttest.HealthyATA("EXAMPLE-SN-0001")
	d.PowerMode = 0x00
	tr, f := newCAM(d)

	_, err := smartdecode.ReadATA(tr, smartdecode.ATAOptions{})

	require.NoError(t, err)
	assert.NotContains(t, f.sentCommands(), uint8(0xE5))
}

func TestCAM_OnlyTheSixListedCommandsReachTheIoctl(t *testing.T) {
	tr, f := newCAM(smarttest.HealthyATA("EXAMPLE-SN-0001"))
	templates := []smartdecode.ATACommand{
		smartdecode.IdentifyCommand(), smartdecode.SmartReadDataCommand(), smartdecode.SmartReadThresholdsCommand(),
		smartdecode.SmartReturnStatusCommand(), smartdecode.CheckPowerModeCommand(), smartdecode.DeviceStatisticsCommand(5),
	}

	for _, template := range templates {
		for command := 0; command < 256; command++ {
			for features := 0; features < 256; features++ {
				cmd := template
				cmd.Command, cmd.Features = uint8(command), uint8(features)
				_, _ = tr.ATA(cmd)
			}
		}
	}

	assert.Equal(t, 8, f.calls, "six commands, and SMART READ DATA and THRESHOLDS reached again through each other's template")
}

func TestCAM_SmartEnableAndTheOfflineTestsNeverReachTheIoctl(t *testing.T) {
	tr, f := newCAM(smarttest.HealthyATA("EXAMPLE-SN-0001"))

	for _, features := range []uint8{0xD8, 0xD9, 0xD2, 0xD4, 0xD3} {
		cmd := smartdecode.SmartReadDataCommand()
		cmd.Features = features
		_, err := tr.ATA(cmd)

		assert.ErrorIs(t, err, smartdecode.ErrCommandNotAllowed, "feature %#x", features)
	}
	assert.Zero(t, f.calls)
}

func TestCAM_EveryRequestThatReachesTheLinkPassesTheWireCheck(t *testing.T) {
	tr, f := newCAM(smarttest.HealthyATA("EXAMPLE-SN-0001"))

	_, err := smartdecode.ReadATA(tr, smartdecode.ATAOptions{SkipIfStandby: true})
	_, _ = tr.ATA(smartdecode.DeviceStatisticsCommand(5))

	require.NoError(t, err)
	require.Len(t, f.requests, 6)
	for i, ccb := range f.requests {
		assert.NoError(t, camVerifyATA(ccb), "request %d", i)
	}
}

func TestCAM_CheckPowerModeReturnsTheSectorCountRegister(t *testing.T) {
	d := smarttest.HealthyATA("EXAMPLE-SN-0001")
	d.PowerMode = 0x80
	tr, _ := newCAM(d)

	res, err := tr.ATA(smartdecode.CheckPowerModeCommand())

	require.NoError(t, err)
	assert.True(t, res.HaveRegisters)
	assert.Equal(t, uint8(0x80), res.Registers.SectorCount)
}

func TestCAM_ReturnStatusReturnsTheLBARegisters(t *testing.T) {
	d := smarttest.HealthyATA("EXAMPLE-SN-0001")
	d.Status = smarttest.ATAStatus{LBAMid: 0xF4, LBAHigh: 0x2C}
	tr, _ := newCAM(d)

	res, err := tr.ATA(smartdecode.SmartReturnStatusCommand())

	require.NoError(t, err)
	assert.Equal(t, uint8(0xF4), res.Registers.LBAMid)
	assert.Equal(t, uint8(0x2C), res.Registers.LBAHigh)
}

func TestCAM_AResidualShortensTheData(t *testing.T) {
	tr, f := newCAM(smarttest.HealthyATA("EXAMPLE-SN-0001"))
	f.resid = 100

	res, err := tr.ATA(smartdecode.IdentifyCommand())

	require.NoError(t, err)
	assert.Len(t, res.Data, 412)
}

func TestCAM_AShortIdentifyPageIsAnErrorOfTheDecoder(t *testing.T) {
	tr, f := newCAM(smarttest.HealthyATA("EXAMPLE-SN-0001"))
	f.resid = 500

	_, err := smartdecode.ReadATA(tr, smartdecode.ATAOptions{})

	assert.ErrorIs(t, err, smartdecode.ErrShortBuffer)
}

func TestCAM_ADriveWithoutSmartOrWithSmartOffEndsTheReadAndNothingEnablesIt(t *testing.T) {
	for name, want := range map[string]error{"unsupported": smartdecode.ErrSMARTUnsupported, "disabled": smartdecode.ErrSMARTDisabled} {
		d := smarttest.HealthyATA("EXAMPLE-SN-0001")
		d.Identify = smarttest.IdentifyBuffer(smarttest.IdentifySpec{
			Model: "EXAMPLE-DISK", Serial: "EXAMPLE-SN-0001", Sectors: 1000, Rotation: 7200,
			SMARTSupported: name != "unsupported", SMARTEnabled: false,
		})
		tr, f := newCAM(d)

		_, err := smartdecode.ReadATA(tr, smartdecode.ATAOptions{})

		assert.ErrorIs(t, err, want, name)
		assert.Equal(t, []uint8{0xEC}, f.sentCommands(), name)
	}
}

func TestCAM_StatusesOfTheKernelMapToTheErrorsOfTheDecoder(t *testing.T) {
	cases := map[string]struct {
		camStatus uint32
		ataStatus uint8
		errReg    uint8
		is        error
	}{
		"command timeout":         {camStatus: statusCmdTimeout, is: smartdecode.ErrTimeout},
		"selection timeout":       {camStatus: statusSelTimeout, is: smartdecode.ErrTimeout},
		"device gone":             {camStatus: statusDevNotThere, is: smartdecode.ErrUnsupported},
		"drive aborts":            {camStatus: statusATAError, ataStatus: 0x51, errReg: 0x04, is: smartdecode.ErrUnsupported},
		"drive reports an error":  {camStatus: statusATAError, ataStatus: 0x51, errReg: 0x40},
		"unknown status":          {camStatus: 0x17},
		"error bit after success": {camStatus: statusCmp, ataStatus: 0x51},
		"busy bit after success":  {camStatus: statusCmp, ataStatus: 0x80},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			tr, f := newCAM(smarttest.HealthyATA("EXAMPLE-SN-0001"))
			f.camStatus, f.ataStatus, f.errReg = c.camStatus, c.ataStatus, c.errReg

			_, err := tr.ATA(smartdecode.IdentifyCommand())

			require.Error(t, err)
			if c.is != nil {
				assert.ErrorIs(t, err, c.is)
			} else {
				assert.NotErrorIs(t, err, smartdecode.ErrTimeout)
				assert.NotErrorIs(t, err, smartdecode.ErrUnsupported)
			}
		})
	}
}

func TestCAM_ErrnoMapping(t *testing.T) {
	cases := map[string]struct {
		errno error
		is    error
	}{
		"EPERM":        {syscall.EPERM, smartdecode.ErrPermission},
		"EACCES":       {syscall.EACCES, smartdecode.ErrPermission},
		"ETIMEDOUT":    {syscall.ETIMEDOUT, smartdecode.ErrTimeout},
		"ENOTTY":       {syscall.ENOTTY, smartdecode.ErrUnsupported},
		"EINVAL":       {syscall.EINVAL, smartdecode.ErrUnsupported},
		"ENXIO":        {syscall.ENXIO, smartdecode.ErrUnsupported},
		"ENODEV":       {syscall.ENODEV, smartdecode.ErrUnsupported},
		"EOPNOTSUPP":   {syscall.EOPNOTSUPP, smartdecode.ErrUnsupported},
		"EIO has none": {syscall.EIO, nil},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			tr, _ := newCAM(smarttest.HealthyATA("EXAMPLE-SN-0001"))
			tr.link.(*fakeCAM).err = c.errno

			_, err := tr.ATA(smartdecode.IdentifyCommand())

			require.Error(t, err)
			if c.is != nil {
				assert.ErrorIs(t, err, c.is)
			} else {
				assert.NotErrorIs(t, err, smartdecode.ErrPermission)
				assert.NotErrorIs(t, err, smartdecode.ErrTimeout)
				assert.NotErrorIs(t, err, smartdecode.ErrUnsupported)
			}
		})
	}
}

func TestCAM_OpenErrorMapping(t *testing.T) {
	err := camMapOpenErr(syscall.EACCES)
	assert.ErrorIs(t, err, smartdecode.ErrFileAccess)
	assert.ErrorIs(t, err, smartdecode.ErrPermission)

	err = camMapOpenErr(syscall.ENOENT)
	assert.NotErrorIs(t, err, smartdecode.ErrPermission)
	assert.Error(t, err)
}

func TestCAM_AnIoctlThatNeverReturnsGivesATimeout(t *testing.T) {
	old := camTimeoutGuard
	camTimeoutGuard = 20 * time.Millisecond
	defer func() { camTimeoutGuard = old }()
	f := &fakeCAM{drive: smarttest.HealthyATA("EXAMPLE-SN-0001"), block: make(chan struct{})}
	defer close(f.block)
	tr := &camTransport{link: f, timeout: 10 * time.Millisecond}

	_, err := tr.ATA(smartdecode.IdentifyCommand())

	assert.ErrorIs(t, err, smartdecode.ErrTimeout)
}

func TestCAM_ADeviceWithAHungIoctlIsNotSentAnotherCommandUntilItReturns(t *testing.T) {
	old := camTimeoutGuard
	camTimeoutGuard = 10 * time.Millisecond
	defer func() { camTimeoutGuard = old }()
	f := &fakeCAM{drive: smarttest.HealthyATA("EXAMPLE-SN-0001"), block: make(chan struct{})}
	in := &inflight{}
	tr := &camTransport{link: f, timeout: 10 * time.Millisecond, inflight: in}

	_, err := tr.ATA(smartdecode.IdentifyCommand())
	require.ErrorIs(t, err, smartdecode.ErrTimeout)
	f.mu.Lock()
	callsAfterTheHang := f.calls
	f.mu.Unlock()
	_, err = tr.ATA(smartdecode.IdentifyCommand())

	assert.ErrorIs(t, err, smartdecode.ErrTimeout)
	f.mu.Lock()
	assert.Equal(t, callsAfterTheHang, f.calls, "the second command stayed in user space")
	f.mu.Unlock()
	close(f.block)
	assert.Eventually(t, func() bool { return !in.held() }, time.Second, 5*time.Millisecond)
	_, err = tr.ATA(smartdecode.IdentifyCommand())
	assert.NoError(t, err, "the device is sent commands again once the hung call returned")
}
