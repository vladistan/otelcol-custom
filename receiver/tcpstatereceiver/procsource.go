// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package tcpstatereceiver

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// procSource reads the Linux /proc tables below root: net/tcp, net/tcp6 and
// sys/net/ipv4/ip_local_port_range. The code is plain Go so tests read fixture files on any OS.
type procSource struct {
	root       string
	tableLimit int64 // bytes read from one table; 0 means maxTableBytes
	truncated  bool  // the last sockets call cut a table at the limit
}

// maxTableBytes caps the read of one /proc/net/tcp or tcp6 table, so a host with huge tables cannot
// grow the collector without bound. maxRangeBytes caps the one-line range file.
const (
	maxTableBytes = 64 << 20
	maxRangeBytes = 4 << 10
)

func (p *procSource) tableCap() int64 {
	if p.tableLimit > 0 {
		return p.tableLimit
	}
	return maxTableBytes
}

// tableTruncated reports whether the last sockets call stopped reading a table at its cap.
func (p *procSource) tableTruncated() bool { return p.truncated }

// linuxStates maps the hex state of a /proc/net/tcp line to a state name.
var linuxStates = map[uint64]string{
	0x01: "established", 0x02: "syn_sent", 0x03: "syn_recv", 0x04: "fin_wait1", 0x05: "fin_wait2",
	0x06: "time_wait", 0x07: "close", 0x08: "close_wait", 0x09: "last_ack", 0x0A: "listen", 0x0B: "closing",
	0x0C: "syn_recv", // NEW_SYN_RECV: a connection request the kernel holds before the full socket exists
}

// sockets reads the IPv4 table, which must be readable, and the IPv6 table, which may be missing
// when IPv6 is off. Any other failure of either read fails the whole read.
func (p *procSource) sockets() ([]socket, error) {
	p.truncated = false
	v4, cut4, err := readCapped(filepath.Join(p.root, "net", "tcp"), p.tableCap())
	if err != nil {
		return nil, err
	}
	socks := parseProcTCP(v4)
	v6, cut6, err := readCapped(filepath.Join(p.root, "net", "tcp6"), p.tableCap())
	switch {
	case err == nil:
		socks = append(socks, parseProcTCP(v6)...)
	case !errors.Is(err, fs.ErrNotExist):
		return nil, err
	}
	p.truncated = cut4 || cut6
	return socks, nil
}

func (p *procSource) portRange() (first, last int, err error) {
	body, cut, err := readCapped(filepath.Join(p.root, "sys", "net", "ipv4", "ip_local_port_range"), maxRangeBytes)
	if err != nil {
		return 0, 0, err
	}
	if cut {
		return 0, 0, fmt.Errorf("port range file is larger than %d bytes", maxRangeBytes)
	}
	return parseRange(string(body))
}

// readCapped reads at most limit bytes of a file. A longer file is cut after its last whole line
// inside the limit, and cut is true.
func readCapped(path string, limit int64) (data []byte, cut bool, err error) {
	f, err := os.Open(path) //nolint:gosec // the path is a /proc table under the configured root
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = f.Close() }()
	data, err = io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, false, err
	}
	if int64(len(data)) <= limit {
		return data, false, nil
	}
	data = data[:limit]
	if i := bytes.LastIndexByte(data, '\n'); i >= 0 {
		data = data[:i+1]
	}
	return data, true, nil
}

// parseProcTCP reads the lines of a /proc/net/tcp or tcp6 table after its header. A line that does
// not parse is skipped. The local address is "<hex address>:<hex port>" and the state is two hex digits.
func parseProcTCP(data []byte) []socket {
	var socks []socket
	lines := bytes.Split(data, []byte("\n"))
	for i, line := range lines {
		if i == 0 {
			continue // header
		}
		fields := strings.Fields(string(line))
		if len(fields) < 4 {
			continue
		}
		_, portHex, ok := strings.Cut(fields[1], ":")
		if !ok {
			continue
		}
		port, err := strconv.ParseUint(portHex, 16, 16)
		if err != nil {
			continue
		}
		code, err := strconv.ParseUint(fields[3], 16, 8)
		if err != nil {
			continue
		}
		state, known := linuxStates[code]
		if !known {
			state = stateUnknown
		}
		socks = append(socks, socket{state: state, port: uint16(port)})
	}
	return socks
}

// parseRange reads the two numbers of ip_local_port_range: the first and last ephemeral port.
func parseRange(text string) (first, last int, err error) {
	fields := strings.Fields(text)
	if len(fields) != 2 {
		return 0, 0, fmt.Errorf("port range %q is not two numbers", strings.TrimSpace(text))
	}
	first, err1 := strconv.Atoi(fields[0])
	last, err2 := strconv.Atoi(fields[1])
	if err1 != nil || err2 != nil {
		return 0, 0, fmt.Errorf("port range %q is not two numbers", strings.TrimSpace(text))
	}
	return checkRange(first, last)
}

// checkRange accepts 1 <= first <= last <= 65535.
func checkRange(first, last int) (int, int, error) {
	if first < 1 || last > 65535 || first > last {
		return 0, 0, fmt.Errorf("port range %d to %d is not valid", first, last)
	}
	return first, last, nil
}
