// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package smartreceiver

import (
	"bytes"
	"encoding/binary"
	"fmt"

	"github.com/vladistan/otelcol-custom/receiver/smartdecode"
)

// The CAM request of FreeBSD 13 amd64 is a union ccb of 1248 bytes. The kernel copies the header fields it
// needs from the caller and takes the bus path from the pass device, so the sender sets only the function
// code, the flags, the timeout and the ATA command. The numbers come from the system headers and are
// pinned by tests. This file has no build tag: tests on every host encode and decode the same bytes.
const (
	camCCBSize = 1248 // sizeof(union ccb)

	camOffRetryCount = 64  // ccb_h.retry_count
	camOffFuncCode   = 80  // ccb_h.func_code
	camOffStatus     = 84  // ccb_h.status
	camOffFlags      = 112 // ccb_h.flags
	camOffTimeout    = 176 // ccb_h.timeout, in milliseconds
	camOffATACmd     = 208 // ccb_ataio.cmd
	camOffATARes     = 222 // ccb_ataio.res
	camOffDataPtr    = 240 // ccb_ataio.data_ptr
	camOffDxferLen   = 248 // ccb_ataio.dxfer_len
	camOffResid      = 252 // ccb_ataio.resid

	camOffPeriphName = 200 // ccb_getdevlist.periph_name
	camOffUnitNumber = 216 // ccb_getdevlist.unit_number
	camOffGDLStatus  = 228 // ccb_getdevlist.status
	camDevIDLen      = 16  // DEV_IDLEN

	camFuncATAIO    = 0x918 // XPT_ATA_IO
	camFuncGDevList = 0x3   // XPT_GDEVLIST

	camDirIn      = 0x40  // CAM_DIR_IN
	camDirNone    = 0xC0  // CAM_DIR_NONE
	camDevQfrzdis = 0x400 // CAM_DEV_QFRZDIS: do not freeze the device queue
	camStatusMask = 0x3F  // CAM_STATUS_MASK

	camReqCmp         = 0x01 // CAM_REQ_CMP
	camDevNotThere    = 0x08 // CAM_DEV_NOT_THERE
	camSelTimeout     = 0x0A // CAM_SEL_TIMEOUT
	camCmdTimeout     = 0x0B // CAM_CMD_TIMEOUT
	camATAStatusError = 0x1C // CAM_ATA_STATUS_ERROR
	camGDLStatusError = 0x03 // CAM_GDEVLIST_ERROR

	camATAIO48Bit      = 0x01 // CAM_ATAIO_48BIT
	camATAIONeedResult = 0x08 // CAM_ATAIO_NEEDRESULT
	camATADeviceLBA    = 0x40 // the LBA bit of the device register

	ataStatusBad = 0x80 | 0x20 | 0x08 | 0x01 // BSY, DF, DRQ, ERR
	ataErrAbort  = 0x04                      // ABRT in the error register
)

// The ioctl requests of /dev/xpt0 and the pass devices: _IOWR(CAM_VERSION, 2 and 3, union ccb).
const (
	camIoctlCommand     uintptr = 0xC4E01A02 // CAMIOCOMMAND
	camIoctlGetPassthru uintptr = 0xC4E01A03 // CAMGETPASSTHRU
)

// camATACmd is struct ata_cmd. Every field is a byte, so the layout has no padding.
type camATACmd struct {
	flags          uint8
	command        uint8
	features       uint8
	lbaLow         uint8
	lbaMid         uint8
	lbaHigh        uint8
	device         uint8
	lbaLowExp      uint8
	lbaMidExp      uint8
	lbaHighExp     uint8
	featuresExp    uint8
	sectorCount    uint8
	sectorCountExp uint8
	control        uint8
}

// camATARes is struct ata_res.
type camATARes struct {
	flags          uint8
	status         uint8
	errReg         uint8
	lbaLow         uint8
	lbaMid         uint8
	lbaHigh        uint8
	device         uint8
	lbaLowExp      uint8
	lbaMidExp      uint8
	lbaHighExp     uint8
	sectorCount    uint8
	sectorCountExp uint8
}

var camLE = binary.LittleEndian

func camPutATACmd(ccb []byte, c camATACmd) {
	copy(ccb[camOffATACmd:], []byte{
		c.flags, c.command, c.features, c.lbaLow, c.lbaMid, c.lbaHigh, c.device,
		c.lbaLowExp, c.lbaMidExp, c.lbaHighExp, c.featuresExp, c.sectorCount, c.sectorCountExp, c.control,
	})
}

func camATACmdAt(ccb []byte) camATACmd {
	b := ccb[camOffATACmd:]
	return camATACmd{
		flags: b[0], command: b[1], features: b[2], lbaLow: b[3], lbaMid: b[4], lbaHigh: b[5], device: b[6],
		lbaLowExp: b[7], lbaMidExp: b[8], lbaHighExp: b[9], featuresExp: b[10], sectorCount: b[11],
		sectorCountExp: b[12], control: b[13],
	}
}

func camATAResAt(ccb []byte) camATARes {
	b := ccb[camOffATARes:]
	return camATARes{
		flags: b[0], status: b[1], errReg: b[2], lbaLow: b[3], lbaMid: b[4], lbaHigh: b[5], device: b[6],
		lbaLowExp: b[7], lbaMidExp: b[8], lbaHighExp: b[9], sectorCount: b[10], sectorCountExp: b[11],
	}
}

// camBuildATA builds the request of one allowed command. The kernel does the retries and the recovery
// the pass driver would add only when asked, so the retry count and the recovery flag stay zero.
func camBuildATA(cmd smartdecode.ATACommand, timeoutMS uint32) ([]byte, error) {
	if err := smartdecode.CheckATA(cmd); err != nil {
		return nil, err
	}
	if timeoutMS == 0 {
		timeoutMS = 1
	}
	dir := uint32(camDirNone)
	if cmd.DataLen > 0 {
		dir = camDirIn
	}
	flags := uint8(camATAIONeedResult)
	if cmd.Is48Bit() {
		flags |= camATAIO48Bit
	}
	ccb := make([]byte, camCCBSize)
	camLE.PutUint32(ccb[camOffFuncCode:], camFuncATAIO)
	camLE.PutUint32(ccb[camOffFlags:], dir|camDevQfrzdis)
	camLE.PutUint32(ccb[camOffTimeout:], timeoutMS)
	camPutATACmd(ccb, camATACmd{
		flags: flags, command: cmd.Command, features: cmd.Features, lbaLow: cmd.LBALow, lbaMid: cmd.LBAMid,
		lbaHigh: cmd.LBAHigh, device: cmd.Device | camATADeviceLBA, sectorCount: cmd.SectorCount,
	})
	camLE.PutUint32(ccb[camOffDxferLen:], uint32(cmd.DataLen))
	return ccb, nil
}

// camAllowed lists the six commands of the allow list that carry the given Device Statistics page.
func camAllowed(page uint8) []smartdecode.ATACommand {
	return []smartdecode.ATACommand{
		smartdecode.IdentifyCommand(), smartdecode.SmartReadDataCommand(), smartdecode.SmartReadThresholdsCommand(),
		smartdecode.SmartReturnStatusCommand(), smartdecode.CheckPowerModeCommand(), smartdecode.DeviceStatisticsCommand(page),
	}
}

// camDecodeATA reads the registers of a request and returns the allowed command they name.
func camDecodeATA(ccb []byte) (smartdecode.ATACommand, bool) {
	if len(ccb) != camCCBSize {
		return smartdecode.ATACommand{}, false
	}
	c := camATACmdAt(ccb)
	for _, cand := range camAllowed(c.lbaMid) {
		if cand.Command == c.command && cand.Features == c.features && cand.SectorCount == c.sectorCount &&
			cand.LBALow == c.lbaLow && cand.LBAMid == c.lbaMid && cand.LBAHigh == c.lbaHigh &&
			cand.Device|camATADeviceLBA == c.device {
			return cand, true
		}
	}
	return smartdecode.ATACommand{}, false
}

// camVerifyATA is the last check before the ioctl. It decodes the request, refuses it unless it names one
// allowed command, builds the request that command needs and refuses any byte that differs, the data
// address aside. Nothing but the six read-only commands passes.
func camVerifyATA(ccb []byte) error {
	cmd, ok := camDecodeATA(ccb)
	if !ok {
		return fmt.Errorf("%w: the request does not name an allowed ATA command", smartdecode.ErrCommandNotAllowed)
	}
	want, err := camBuildATA(cmd, camLE.Uint32(ccb[camOffTimeout:]))
	if err != nil {
		return err
	}
	got := bytes.Clone(ccb)
	clear(got[camOffDataPtr : camOffDataPtr+8])
	if !bytes.Equal(got, want) {
		return fmt.Errorf("%w: the request carries more than the command %#02x", smartdecode.ErrCommandNotAllowed, cmd.Command)
	}
	return nil
}

// camSetDataPtr puts the address of the data buffer in the request.
func camSetDataPtr(ccb []byte, p uintptr) { camLE.PutUint64(ccb[camOffDataPtr:], uint64(p)) }

// camParseATA turns the answered request and its data buffer into a result or an error.
func camParseATA(ccb, data []byte, cmd smartdecode.ATACommand) (smartdecode.ATAResult, error) {
	status := camLE.Uint32(ccb[camOffStatus:]) & camStatusMask
	res := camATAResAt(ccb)
	switch status {
	case camReqCmp:
		if res.status&ataStatusBad != 0 {
			return smartdecode.ATAResult{}, fmt.Errorf("the drive reported status %#02x and error %#02x", res.status, res.errReg)
		}
	case camCmdTimeout, camSelTimeout:
		return smartdecode.ATAResult{}, fmt.Errorf("%w: CAM status %#02x", smartdecode.ErrTimeout, status)
	case camDevNotThere:
		return smartdecode.ATAResult{}, fmt.Errorf("%w: the device is not there", smartdecode.ErrUnsupported)
	case camATAStatusError:
		if res.errReg&ataErrAbort != 0 {
			return smartdecode.ATAResult{}, fmt.Errorf("%w: the drive aborted the command", smartdecode.ErrUnsupported)
		}
		return smartdecode.ATAResult{}, fmt.Errorf("the drive reported status %#02x and error %#02x", res.status, res.errReg)
	default:
		return smartdecode.ATAResult{}, fmt.Errorf("CAM status %#02x", status)
	}
	out := smartdecode.ATAResult{
		HaveRegisters: true,
		Registers: smartdecode.ATARegisters{
			Error: res.errReg, SectorCount: res.sectorCount, LBALow: res.lbaLow, LBAMid: res.lbaMid,
			LBAHigh: res.lbaHigh, Device: res.device, Status: res.status,
		},
	}
	if cmd.DataLen > 0 {
		n := cmd.DataLen - int(camLE.Uint32(ccb[camOffResid:]))
		if n < 0 || n > len(data) {
			n = len(data)
		}
		out.Data = data[:n]
	}
	return out, nil
}

// camBuildGetPassthru is the request that asks /dev/xpt0 for the pass device of a drive.
func camBuildGetPassthru(periph string, unit uint32) []byte {
	ccb := make([]byte, camCCBSize)
	camLE.PutUint32(ccb[camOffFuncCode:], camFuncGDevList)
	copy(ccb[camOffPeriphName:camOffPeriphName+camDevIDLen-1], periph)
	camLE.PutUint32(ccb[camOffUnitNumber:], unit)
	return ccb
}

// camParsePassthru reads the pass driver name and unit the kernel wrote back.
func camParsePassthru(ccb []byte) (string, uint32, error) {
	if len(ccb) != camCCBSize {
		return "", 0, fmt.Errorf("the pass-through answer has %d bytes", len(ccb))
	}
	if camLE.Uint32(ccb[camOffGDLStatus:]) == camGDLStatusError {
		return "", 0, fmt.Errorf("the kernel found no pass device")
	}
	name := ccb[camOffPeriphName : camOffPeriphName+camDevIDLen]
	if i := bytes.IndexByte(name, 0); i >= 0 {
		name = name[:i]
	}
	if len(name) == 0 {
		return "", 0, fmt.Errorf("the kernel returned no pass driver name")
	}
	return string(name), camLE.Uint32(ccb[camOffUnitNumber:]), nil
}
