// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package smartreceiver

import (
	"encoding/binary"
	"testing"
	"unsafe"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vladistan/otelcol-custom/receiver/smartdecode"
)

// iowr is _IOWR(group, num, size) of <sys/ioccom.h> on FreeBSD.
func iowr(group byte, num, size uint32) uint32 {
	return 0xC0000000 | (size&0x1FFF)<<16 | uint32(group)<<8 | num
}

func TestCAMLayoutMatchesTheKernelHeaders(t *testing.T) {
	// The numbers are those printed from the FreeBSD 13.1 amd64 headers.
	assert.Equal(t, 1248, camCCBSize)
	assert.Equal(t, uintptr(14), unsafe.Sizeof(camATACmd{}))
	assert.Equal(t, uintptr(12), unsafe.Sizeof(camATARes{}))

	cmd := camATACmd{}
	for field, want := range map[string][2]uintptr{
		"flags":       {unsafe.Offsetof(cmd.flags), 0},
		"command":     {unsafe.Offsetof(cmd.command), 1},
		"features":    {unsafe.Offsetof(cmd.features), 2},
		"lbaLow":      {unsafe.Offsetof(cmd.lbaLow), 3},
		"lbaMid":      {unsafe.Offsetof(cmd.lbaMid), 4},
		"lbaHigh":     {unsafe.Offsetof(cmd.lbaHigh), 5},
		"device":      {unsafe.Offsetof(cmd.device), 6},
		"sectorCount": {unsafe.Offsetof(cmd.sectorCount), 11},
		"control":     {unsafe.Offsetof(cmd.control), 13},
	} {
		assert.Equal(t, want[1], want[0], "ata_cmd.%s", field)
	}
	res := camATARes{}
	for field, want := range map[string][2]uintptr{
		"status":      {unsafe.Offsetof(res.status), 1},
		"errReg":      {unsafe.Offsetof(res.errReg), 2},
		"lbaLow":      {unsafe.Offsetof(res.lbaLow), 3},
		"lbaMid":      {unsafe.Offsetof(res.lbaMid), 4},
		"lbaHigh":     {unsafe.Offsetof(res.lbaHigh), 5},
		"device":      {unsafe.Offsetof(res.device), 6},
		"sectorCount": {unsafe.Offsetof(res.sectorCount), 10},
	} {
		assert.Equal(t, want[1], want[0], "ata_res.%s", field)
	}

	assert.Equal(t, 208, camOffATACmd)
	assert.Equal(t, 222, camOffATARes)
	assert.Equal(t, camOffATACmd+int(unsafe.Sizeof(camATACmd{})), camOffATARes, "ata_res follows ata_cmd")
	assert.Equal(t, 240, camOffDataPtr)
	assert.Equal(t, 248, camOffDxferLen)
	assert.Equal(t, 252, camOffResid)
	assert.Equal(t, 80, camOffFuncCode)
	assert.Equal(t, 84, camOffStatus)
	assert.Equal(t, 112, camOffFlags)
	assert.Equal(t, 176, camOffTimeout)
	assert.Less(t, camOffATARes+int(unsafe.Sizeof(camATARes{})), camOffDataPtr)
	assert.Less(t, camOffResid+4, camCCBSize)
}

func TestCAMIoctlNumbersAreTheCamVersionCalls(t *testing.T) {
	const camVersion = 0x1A
	assert.Equal(t, uintptr(iowr(camVersion, 2, camCCBSize)), camIoctlCommand)
	assert.Equal(t, uintptr(iowr(camVersion, 3, camCCBSize)), camIoctlGetPassthru)
	assert.Equal(t, uintptr(0xC4E01A02), camIoctlCommand)
	assert.Equal(t, uintptr(0xC4E01A03), camIoctlGetPassthru)
}

// wire reads the fields of a request the kernel would copy.
type wire struct {
	funcCode, retry, flags, timeout, dxfer uint32
	cmd                                    camATACmd
}

func readWire(ccb []byte) wire {
	le := binary.LittleEndian
	return wire{
		funcCode: le.Uint32(ccb[camOffFuncCode:]),
		retry:    le.Uint32(ccb[camOffRetryCount:]),
		flags:    le.Uint32(ccb[camOffFlags:]),
		timeout:  le.Uint32(ccb[camOffTimeout:]),
		dxfer:    le.Uint32(ccb[camOffDxferLen:]),
		cmd:      camATACmdAt(ccb),
	}
}

func TestCAMBuildATA_SetsTheHeaderAndTheRegistersOfEachAllowedCommand(t *testing.T) {
	const (
		dirIn   = 0x40
		dirNone = 0xC0
		qfrzdis = 0x400
		needRes = 0x08
		bit48   = 0x01
	)
	cases := map[string]struct {
		cmd  smartdecode.ATACommand
		want wire
	}{
		"identify": {smartdecode.IdentifyCommand(), wire{
			flags: dirIn | qfrzdis, dxfer: 512,
			cmd: camATACmd{flags: needRes, command: 0xEC, device: 0x40, sectorCount: 1},
		}},
		"smart read data": {smartdecode.SmartReadDataCommand(), wire{
			flags: dirIn | qfrzdis, dxfer: 512,
			cmd: camATACmd{flags: needRes, command: 0xB0, features: 0xD0, lbaMid: 0x4F, lbaHigh: 0xC2, device: 0x40, sectorCount: 1},
		}},
		"smart read thresholds": {smartdecode.SmartReadThresholdsCommand(), wire{
			flags: dirIn | qfrzdis, dxfer: 512,
			cmd: camATACmd{flags: needRes, command: 0xB0, features: 0xD1, lbaMid: 0x4F, lbaHigh: 0xC2, device: 0x40, sectorCount: 1},
		}},
		"smart return status": {smartdecode.SmartReturnStatusCommand(), wire{
			flags: dirNone | qfrzdis,
			cmd:   camATACmd{flags: needRes, command: 0xB0, features: 0xDA, lbaMid: 0x4F, lbaHigh: 0xC2, device: 0x40},
		}},
		"check power mode": {smartdecode.CheckPowerModeCommand(), wire{
			flags: dirNone | qfrzdis,
			cmd:   camATACmd{flags: needRes, command: 0xE5, device: 0x40},
		}},
		"read log ext": {smartdecode.DeviceStatisticsCommand(5), wire{
			flags: dirIn | qfrzdis, dxfer: 512,
			cmd: camATACmd{flags: needRes | bit48, command: 0x2F, lbaLow: 4, lbaMid: 5, device: 0x40, sectorCount: 1},
		}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			ccb, err := camBuildATA(c.cmd, 5000)

			require.NoError(t, err)
			require.Len(t, ccb, 1248)
			want := c.want
			want.funcCode, want.timeout = 0x918, 5000
			assert.Equal(t, want, readWire(ccb))
			assert.Zero(t, binary.LittleEndian.Uint64(ccb[camOffDataPtr:]), "the data address is set by the sender")
		})
	}
}

func TestCAMBuildATA_RefusesWhatTheAllowListRefuses(t *testing.T) {
	for _, features := range []uint8{0xD8, 0xD9, 0xD2, 0xD4, 0xD3} { // SMART ENABLE, DISABLE, and the off-line tests
		cmd := smartdecode.SmartReadDataCommand()
		cmd.Features = features

		ccb, err := camBuildATA(cmd, 5000)

		assert.ErrorIs(t, err, smartdecode.ErrCommandNotAllowed, "feature %#x", features)
		assert.Nil(t, ccb)
	}
	for _, command := range []uint8{0xEF, 0xE0, 0xE1, 0xE6, 0xCA, 0xC8, 0x25, 0x35, 0xF1} { // SET FEATURES, STANDBY, SLEEP, writes, DMA read, security
		cmd := smartdecode.IdentifyCommand()
		cmd.Command = command

		_, err := camBuildATA(cmd, 5000)

		assert.ErrorIs(t, err, smartdecode.ErrCommandNotAllowed, "command %#x", command)
	}
}

func TestCAMBuildATA_ATimeoutBelowOneMillisecondIsOneMillisecond(t *testing.T) {
	ccb, err := camBuildATA(smartdecode.CheckPowerModeCommand(), 0)

	require.NoError(t, err)
	assert.Equal(t, uint32(1), readWire(ccb).timeout)
}

func TestCAMVerifyATA_PassesTheRequestsTheBuilderMakes(t *testing.T) {
	for _, cmd := range []smartdecode.ATACommand{
		smartdecode.IdentifyCommand(), smartdecode.SmartReadDataCommand(), smartdecode.SmartReadThresholdsCommand(),
		smartdecode.SmartReturnStatusCommand(), smartdecode.CheckPowerModeCommand(), smartdecode.DeviceStatisticsCommand(5),
	} {
		ccb, err := camBuildATA(cmd, 5000)
		require.NoError(t, err)

		assert.NoError(t, camVerifyATA(ccb), "command %#x", cmd.Command)
		camSetDataPtr(ccb, 0x1234_5678)
		assert.NoError(t, camVerifyATA(ccb), "a data address is allowed")
	}
}

func TestCAMVerifyATA_RefusesAnyRequestThatIsNotExactlyOneAllowedCommand(t *testing.T) {
	good, err := camBuildATA(smartdecode.SmartReadDataCommand(), 5000)
	require.NoError(t, err)
	tamper := map[string]func(ccb []byte){
		"function code":     func(c []byte) { c[camOffFuncCode]++ },
		"retry count":       func(c []byte) { c[camOffRetryCount] = 3 },
		"header flag":       func(c []byte) { c[camOffFlags+1] |= 0x08 },
		"direction":         func(c []byte) { c[camOffFlags] = 0x80 },
		"transfer length":   func(c []byte) { c[camOffDxferLen+1] = 4 },
		"command byte":      func(c []byte) { c[camOffATACmd+1] = 0xEF },
		"feature byte":      func(c []byte) { c[camOffATACmd+2] = 0xD8 },
		"sector count":      func(c []byte) { c[camOffATACmd+11] = 2 },
		"device byte":       func(c []byte) { c[camOffATACmd+6] = 0x00 },
		"high feature byte": func(c []byte) { c[camOffATACmd+10] = 1 },
		"control byte":      func(c []byte) { c[camOffATACmd+13] = 0x04 },
		"stray header byte": func(c []byte) { c[camOffATACmd-1] = 1 },
		"stray tail byte":   func(c []byte) { c[camCCBSize-1] = 1 },
	}
	for name, mutate := range tamper {
		t.Run(name, func(t *testing.T) {
			ccb := append([]byte(nil), good...)
			mutate(ccb)

			assert.Error(t, camVerifyATA(ccb))
		})
	}
	assert.Error(t, camVerifyATA(good[:len(good)-1]), "a short request")
	assert.Error(t, camVerifyATA(nil))
}

func TestCAMGetPassthru_AsksForTheNamedDriveAndReadsTheAnswer(t *testing.T) {
	ccb := camBuildGetPassthru("ada", 3)

	require.Len(t, ccb, 1248)
	assert.Equal(t, uint32(0x3), binary.LittleEndian.Uint32(ccb[camOffFuncCode:]))
	assert.Equal(t, "ada", string(ccb[camOffPeriphName:camOffPeriphName+3]))
	assert.Equal(t, byte(0), ccb[camOffPeriphName+3])
	assert.Equal(t, uint32(3), binary.LittleEndian.Uint32(ccb[camOffUnitNumber:]))

	copy(ccb[camOffPeriphName:], "pass\x00")
	binary.LittleEndian.PutUint32(ccb[camOffUnitNumber:], 7)
	name, unit, err := camParsePassthru(ccb)

	require.NoError(t, err)
	assert.Equal(t, "pass", name)
	assert.Equal(t, uint32(7), unit)
}

func TestCAMGetPassthru_RefusesAnErrorStatusAndAnEmptyName(t *testing.T) {
	ccb := camBuildGetPassthru("ada", 0)
	copy(ccb[camOffPeriphName:], "pass\x00")
	binary.LittleEndian.PutUint32(ccb[camOffGDLStatus:], 0x3)
	_, _, err := camParsePassthru(ccb)
	assert.Error(t, err)

	ccb = camBuildGetPassthru("ada", 0)
	copy(ccb[camOffPeriphName:], "\x00")
	_, _, err = camParsePassthru(ccb)
	assert.Error(t, err)
}

func TestCAMPeriphUnit(t *testing.T) {
	for name, want := range map[string]struct {
		periph string
		unit   uint32
		ok     bool
	}{
		"ada0":    {"ada", 0, true},
		"ada12":   {"ada", 12, true},
		"nvme3":   {"nvme", 3, true},
		"ada":     {},
		"ada0p1":  {},
		"ada-1":   {},
		"":        {},
		"1ada":    {},
		"ada4294": {"ada", 4294, true},
	} {
		periph, unit, ok := camPeriphUnit(name)

		assert.Equal(t, want.ok, ok, name)
		assert.Equal(t, want.periph, periph, name)
		assert.Equal(t, want.unit, unit, name)
	}
}
