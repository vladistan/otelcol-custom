// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

//go:build darwin && cgo

package macthermalreceiver

/*
#cgo LDFLAGS: -framework IOKit
#include <IOKit/IOKitLib.h>
#include <mach/mach.h>
#include <stdint.h>

typedef struct { char major, minor, build, reserved; uint16_t release; } smcVersion;
typedef struct { uint16_t version, length; uint32_t cpuPLimit, gpuPLimit, memPLimit; } smcPLimit;
typedef struct { uint32_t dataSize, dataType; char dataAttributes; } smcKeyInfo;
typedef struct {
	uint32_t key;
	smcVersion vers;
	smcPLimit pLimitData;
	smcKeyInfo keyInfo;
	char result, status, data8;
	uint32_t data32;
	uint8_t bytes[32];
} smcKeyData;

static io_service_t smcFindService(void) {
	return IOServiceGetMatchingService(0, IOServiceMatching("AppleSMC"));
}

static kern_return_t smcOpen(io_service_t service, io_connect_t *conn) {
	return IOServiceOpen(service, mach_task_self(), 0, conn);
}

static kern_return_t smcCall(io_connect_t conn, smcKeyData *in, smcKeyData *out) {
	size_t outSize = sizeof(smcKeyData);
	return IOConnectCallStructMethod(conn, 2, in, sizeof(smcKeyData), out, &outSize);
}
*/
import "C"

import (
	"fmt"
	"unsafe"
)

const (
	smcSelectorReadBytes = 5
	smcSelectorReadIndex = 8
	smcSelectorKeyInfo   = 9
	smcResultKeyMissing  = 0x84
)

// ioKitSMC reads the SMC through the AppleSMC IOKit service. It only reads.
type ioKitSMC struct {
	conn C.io_connect_t
}

// openIOKitSMC opens the AppleSMC service; it needs no root.
func openIOKitSMC() (smcSource, error) {
	service := C.smcFindService()
	if service == 0 {
		return nil, fmt.Errorf("the AppleSMC service is not found")
	}
	defer C.IOObjectRelease(service)
	var conn C.io_connect_t
	if status := C.smcOpen(service, &conn); status != C.KERN_SUCCESS {
		return nil, fmt.Errorf("cannot open the AppleSMC service: kern_return %#x", int(status))
	}
	return &ioKitSMC{conn: conn}, nil
}

// Close ends the IOKit connection; do not use the source afterwards.
func (s *ioKitSMC) Close() error {
	if status := C.IOServiceClose(s.conn); status != C.KERN_SUCCESS {
		return fmt.Errorf("cannot close the AppleSMC service: kern_return %#x", int(status))
	}
	return nil
}

// Read asks the SMC for the size and type of a key, then for its bytes.
// A key the model lacks gives errKeyMissing.
func (s *ioKitSMC) Read(key string) (smcValue, error) {
	if len(key) != 4 {
		return smcValue{}, fmt.Errorf("smc key %q is not four characters", key)
	}
	var in, out C.smcKeyData
	in.key = fourCharCode(key)
	in.data8 = smcSelectorKeyInfo
	if err := s.call(&in, &out); err != nil {
		return smcValue{}, fmt.Errorf("key info for %s: %w", key, err)
	}
	answer := out.keyInfo
	if answer.dataSize == 0 || answer.dataSize > 32 {
		return smcValue{}, fmt.Errorf("key %s reports %d bytes", key, int(answer.dataSize))
	}
	in.keyInfo.dataSize = answer.dataSize
	in.data8 = smcSelectorReadBytes
	if err := s.call(&in, &out); err != nil {
		return smcValue{}, fmt.Errorf("read of %s: %w", key, err)
	}
	return smcValue{
		Type:  fourCharString(uint32(answer.dataType)),
		Bytes: C.GoBytes(unsafe.Pointer(&out.bytes[0]), C.int(answer.dataSize)),
	}, nil
}

// keyAt returns the name of the key at an index; it lists the keys of a model.
func (s *ioKitSMC) keyAt(index uint32) (string, error) {
	var in, out C.smcKeyData
	in.data8 = smcSelectorReadIndex
	in.data32 = C.uint32_t(index)
	if err := s.call(&in, &out); err != nil {
		return "", fmt.Errorf("key at index %d: %w", index, err)
	}
	return fourCharString(uint32(out.key)), nil
}

// call runs one SMC request and maps the SMC result code to an error.
func (s *ioKitSMC) call(in, out *C.smcKeyData) error {
	if status := C.smcCall(s.conn, in, out); status != C.KERN_SUCCESS {
		return fmt.Errorf("smc call failed: kern_return %#x", int(status))
	}
	switch code := uint8(out.result); code {
	case 0:
		return nil
	case smcResultKeyMissing:
		return errKeyMissing
	default:
		return fmt.Errorf("smc result code %#x", int(code))
	}
}

func fourCharCode(s string) C.uint32_t {
	return C.uint32_t(uint32(s[0])<<24 | uint32(s[1])<<16 | uint32(s[2])<<8 | uint32(s[3]))
}

func fourCharString(code uint32) string {
	return string([]byte{byte(code >> 24), byte(code >> 16), byte(code >> 8), byte(code)})
}
