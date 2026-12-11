// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package tcpstatereceiver

import (
	"encoding/binary"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The buffer a macOS kernel returns for net.inet.tcp.pcblist_n: an xinpgen header of 24 bytes, then
// for each TCP socket six records (the pcb, the socket, two socket buffers, the statistics, the TCP
// control block), each starting with its length and kind and padded to 8 bytes, then an xinpgen
// trailer. The sizes below are those of a macOS 14 kernel, checked against netstat on a live host.
const (
	fakeHeaderLen = 24
	fakeKindInpcb = 0x10
	fakeKindTCPCB = 0x20
)

type fakePCB struct {
	port  uint16 // local port, network byte order in the record
	state int32  // the BSD t_state number
}

// fakeRecord builds one record of the given kind and length, padded to 8 bytes.
func fakeRecord(kind uint32, length int, fill func(rec []byte)) []byte {
	rec := make([]byte, (length+7)&^7)
	binary.LittleEndian.PutUint32(rec[0:4], uint32(length))
	binary.LittleEndian.PutUint32(rec[4:8], kind)
	if fill != nil {
		fill(rec)
	}
	return rec
}

func fakeXinpgen(count int) []byte {
	b := make([]byte, fakeHeaderLen)
	binary.LittleEndian.PutUint32(b[0:4], fakeHeaderLen)
	binary.LittleEndian.PutUint32(b[4:8], uint32(count))
	return b
}

// fakePCBList encodes a pcblist_n buffer for the given sockets.
func fakePCBList(pcbs ...fakePCB) []byte {
	out := fakeXinpgen(len(pcbs))
	for _, p := range pcbs {
		out = append(out, fakeRecord(fakeKindInpcb, 104, func(rec []byte) {
			binary.BigEndian.PutUint16(rec[18:20], p.port)
		})...)
		out = append(out, fakeRecord(0x01, 104, nil)...)
		out = append(out, fakeRecord(0x02, 32, nil)...)
		out = append(out, fakeRecord(0x04, 32, nil)...)
		out = append(out, fakeRecord(0x08, 136, nil)...)
		out = append(out, fakeRecord(fakeKindTCPCB, 204, func(rec []byte) {
			binary.LittleEndian.PutUint32(rec[36:40], uint32(p.state))
		})...)
	}
	return append(out, fakeXinpgen(len(pcbs))...)
}

func TestParsePCBList_CountsPerStateAndPorts(t *testing.T) {
	buf := fakePCBList(
		fakePCB{port: 22, state: 1},    // listen
		fakePCB{port: 49152, state: 4}, // established
		fakePCB{port: 49153, state: 4}, // established
		fakePCB{port: 65535, state: 10},
		fakePCB{port: 50000, state: 5},
	)

	socks, err := parsePCBList(buf)

	require.NoError(t, err)
	assert.Equal(t, map[string]int{"listen": 1, "established": 2, "time_wait": 1, "close_wait": 1}, countByState(socks))
	ports := []uint16{}
	for _, s := range socks {
		ports = append(ports, s.port)
	}
	assert.Equal(t, []uint16{22, 49152, 49153, 65535, 50000}, ports)
}

func TestParsePCBList_StateNumbers(t *testing.T) {
	want := map[int32]string{
		0: "close", 1: "listen", 2: "syn_sent", 3: "syn_recv", 4: "established", 5: "close_wait",
		6: "fin_wait1", 7: "closing", 8: "last_ack", 9: "fin_wait2", 10: "time_wait",
		11: "unknown", -1: "unknown",
	}
	for number, state := range want {
		socks, err := parsePCBList(fakePCBList(fakePCB{port: 80, state: number}))

		require.NoError(t, err)
		require.Len(t, socks, 1, "state %d", number)
		assert.Equal(t, state, socks[0].state, "state %d", number)
	}
}

func TestParsePCBList_NoSockets(t *testing.T) {
	socks, err := parsePCBList(fakePCBList())

	require.NoError(t, err)
	assert.Empty(t, socks)
}

func TestParsePCBList_BadBuffers(t *testing.T) {
	good := fakePCBList(fakePCB{port: 80, state: 4})
	cases := map[string][]byte{
		"empty":                   {},
		"shorter than the header": good[:10],
		"cut in a record":         good[:fakeHeaderLen+50],
		"zero length record":      append(append([]byte{}, good[:fakeHeaderLen]...), make([]byte, 80)...),
		"record past the end": func() []byte {
			b := append([]byte{}, good...)
			binary.LittleEndian.PutUint32(b[fakeHeaderLen:], 1<<20)
			return b
		}(),
	}
	for name, buf := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := parsePCBList(buf)

			assert.Error(t, err)
		})
	}
}

func TestPCBSource_ReadsTheListAndTheRange(t *testing.T) {
	src := &pcbSource{
		readList: func() ([]byte, error) { return fakePCBList(fakePCB{port: 49152, state: 4}), nil },
		readPort: func(name string) (uint32, error) {
			return map[string]uint32{"net.inet.ip.portrange.first": 49152, "net.inet.ip.portrange.last": 65535}[name], nil
		},
	}

	socks, err := src.sockets()
	require.NoError(t, err)
	assert.Len(t, socks, 1)

	first, last, err := src.portRange()
	require.NoError(t, err)
	assert.Equal(t, 49152, first)
	assert.Equal(t, 65535, last)
	assert.Equal(t, 16384, last-first+1, "the range size the metric reports")
}

func TestPCBSource_FailedReads(t *testing.T) {
	boom := errors.New("sysctl failed")
	src := &pcbSource{
		readList: func() ([]byte, error) { return nil, boom },
		readPort: func(string) (uint32, error) { return 0, boom },
	}

	_, err := src.sockets()
	assert.ErrorIs(t, err, boom)

	_, _, err = src.portRange()
	assert.ErrorIs(t, err, boom)
}

func TestPCBSource_RangeValidated(t *testing.T) {
	src := &pcbSource{
		readPort: func(name string) (uint32, error) {
			if name == "net.inet.ip.portrange.first" {
				return 65535, nil
			}
			return 49152, nil // last below first
		},
	}

	_, _, err := src.portRange()

	assert.Error(t, err)
}
