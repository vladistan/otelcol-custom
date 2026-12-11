// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package tcpstatereceiver

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// Layout of the buffer the macOS kernel returns for net.inet.tcp.pcblist_n, as read from the xnu
// headers and checked against a live macOS 14 host (the socket counts per state equal netstat's):
//   - an xinpgen header; its first uint32 is its length, 24 bytes;
//   - for each TCP socket, records that each start with a uint32 length and a uint32 kind and are
//     padded to a multiple of 8 bytes: the pcb (xinpcb_n, kind 0x10), the socket, two socket
//     buffers, the statistics, and the TCP control block (xtcpcb_n, kind 0x20);
//   - an xinpgen trailer.
//
// The local port is the big-endian uint16 at byte 18 of the pcb record. The BSD TCP state is the
// host-endian int32 at byte 36 of the control block record. Macs are little-endian.
const (
	pcbKindInpcb = 0x10
	pcbKindTCPCB = 0x20

	pcbLocalPortOffset = 18
	pcbStateOffset     = 36
	pcbMinInpcbLen     = pcbLocalPortOffset + 2
	pcbMinTCPCBLen     = pcbStateOffset + 4
	pcbRecordHeaderLen = 8
)

var errPCBLayout = errors.New("the TCP socket list has an unexpected layout")

// bsdStates maps the BSD t_state number (netinet/tcp_fsm.h) to a state name.
var bsdStates = map[int32]string{
	0: "close", 1: "listen", 2: "syn_sent", 3: "syn_recv", 4: "established", 5: "close_wait",
	6: "fin_wait1", 7: "closing", 8: "last_ack", 9: "fin_wait2", 10: "time_wait",
}

// parsePCBList reads a pcblist_n buffer. A socket counts once both its pcb and its control block
// are read; a buffer that stops inside a record or lists a record that does not fit is an error.
func parsePCBList(buf []byte) ([]socket, error) {
	if len(buf) < 8 {
		return nil, fmt.Errorf("%w: %d bytes", errPCBLayout, len(buf))
	}
	le := binary.LittleEndian
	header := int(le.Uint32(buf[0:4]))
	if header < 8 || header > len(buf) {
		return nil, fmt.Errorf("%w: header length %d", errPCBLayout, header)
	}
	var (
		socks   []socket
		port    uint16
		hasPort bool
	)
	pos := header
	for len(buf)-pos > header { // the last `header` bytes are the trailer
		if len(buf)-pos < pcbRecordHeaderLen {
			return nil, fmt.Errorf("%w: cut at byte %d", errPCBLayout, pos)
		}
		length := int(le.Uint32(buf[pos : pos+4]))
		kind := le.Uint32(buf[pos+4 : pos+8])
		if length < pcbRecordHeaderLen || pos+length > len(buf) {
			return nil, fmt.Errorf("%w: record of %d bytes at byte %d", errPCBLayout, length, pos)
		}
		rec := buf[pos : pos+length]
		switch kind {
		case pcbKindInpcb:
			if length < pcbMinInpcbLen {
				return nil, fmt.Errorf("%w: pcb record of %d bytes", errPCBLayout, length)
			}
			port, hasPort = binary.BigEndian.Uint16(rec[pcbLocalPortOffset:]), true
		case pcbKindTCPCB:
			if length < pcbMinTCPCBLen {
				return nil, fmt.Errorf("%w: control block record of %d bytes", errPCBLayout, length)
			}
			if hasPort {
				state, known := bsdStates[int32(le.Uint32(rec[pcbStateOffset:]))]
				if !known {
					state = stateUnknown
				}
				socks = append(socks, socket{state: state, port: port})
			}
			hasPort = false
		}
		pos += (length + 7) &^ 7
	}
	return socks, nil
}

// pcbSource reads the macOS tables through two functions, so tests give it a fake buffer.
type pcbSource struct {
	readList func() ([]byte, error)
	readPort func(name string) (uint32, error)
}

func (p *pcbSource) sockets() ([]socket, error) {
	buf, err := p.readList()
	if err != nil {
		return nil, err
	}
	return parsePCBList(buf)
}

func (p *pcbSource) portRange() (first, last int, err error) {
	lo, err := p.readPort("net.inet.ip.portrange.first")
	if err != nil {
		return 0, 0, err
	}
	hi, err := p.readPort("net.inet.ip.portrange.last")
	if err != nil {
		return 0, 0, err
	}
	return checkRange(int(lo), int(hi))
}
