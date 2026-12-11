// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package ipsecreceiver

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// maxOutput caps what one command run may print.
const maxOutput = 4 << 20

var (
	reSAHeader  = regexp.MustCompile(`^\s*Security Associations`)
	reIKELine   = regexp.MustCompile(`^\s*([^\s\[\]{}:]+)\[(\d+)\]:\s+(CREATED|ESTABLISHED|CONNECTING|REKEYING|REKEYED|DELETING|PASSIVE|DESTROYING)\b(.*)$`)
	reIKESPIs   = regexp.MustCompile(`^\s*([^\s\[\]{}:]+)\[(\d+)\]:\s+IKEv([12]) SPIs:(.*)$`)
	reChildLine = regexp.MustCompile(`^\s*([^\s\[\]{}:]+)\{(\d+)\}:\s+([A-Z]+),\s*(.*)$`)
	reChildData = regexp.MustCompile(`^\s*([^\s\[\]{}:]+)\{(\d+)\}:\s+.*\bbytes_i\b`)
	reReqid     = regexp.MustCompile(`reqid (\d+)`)
	reAgo       = regexp.MustCompile(`(\d+) (second|minute|hour|day)s? ago`)
	reRekey     = regexp.MustCompile(`rekeying in (\d+) (second|minute|hour|day)s?`)
	reReauth    = regexp.MustCompile(`reauthentication in (\d+) (second|minute|hour|day)s?`)
	reBytesIn   = regexp.MustCompile(`(\d+) bytes_i(?: \((\d+) pkts?(?:, (\d+)([smhd]) ago)?\))?`)
	reBytesOut  = regexp.MustCompile(`(\d+) bytes_o(?: \((\d+) pkts?(?:, (\d+)([smhd]) ago)?\))?`)
)

func unitSeconds(u string) int64 {
	switch u[0] {
	case 'm':
		return 60
	case 'h':
		return 3600
	case 'd':
		return 86400
	}
	return 1
}

func spanSeconds(re *regexp.Regexp, s string) int64 {
	m := re.FindStringSubmatch(s)
	if m == nil {
		return unknown
	}
	n, _ := strconv.ParseInt(m[1], 10, 64)
	return n * unitSeconds(m[2])
}

func atoi(s string) int64 {
	if s == "" {
		return unknown
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return unknown
	}
	return n
}

// parseTraffic reads `N bytes_x (M pkts, Ts ago)`; the pieces are unknown when absent.
func parseTraffic(re *regexp.Regexp, line string) (bytesN, pkts, ago int64) {
	m := re.FindStringSubmatch(line)
	if m == nil {
		return unknown, unknown, unknown
	}
	ago = unknown
	if m[3] != "" {
		ago = atoi(m[3]) * unitSeconds(m[4])
	}
	return atoi(m[1]), atoi(m[2]), ago
}

// parseStatusall parses the Security Associations block of strongSwan 5.8
// `ipsec statusall` output. A child line belongs to the IKE SA listed above it,
// whose name may differ from the child's. Lines it does not know are ignored and never kept.
func parseStatusall(text string) ([]ikeSA, error) {
	var sas []ikeSA
	inSAs := false
	last := map[string]int{}
	for _, line := range strings.Split(text, "\n") {
		if reSAHeader.MatchString(line) {
			inSAs = true
			continue
		}
		if !inSAs {
			continue
		}
		if m := reIKELine.FindStringSubmatch(line); m != nil {
			sas = append(sas, ikeSA{
				conn: m[1], id: m[2], state: m[3], age: spanSeconds(reAgo, m[4]),
				rekeyIn: unknown, reauthIn: unknown,
			})
			last[m[1]] = len(sas) - 1
			continue
		}
		if m := reIKESPIs.FindStringSubmatch(line); m != nil {
			if i, ok := last[m[1]]; ok {
				sas[i].version = m[3]
				sas[i].rekeyIn = spanSeconds(reRekey, m[4])
				sas[i].reauthIn = spanSeconds(reReauth, m[4])
			}
			continue
		}
		if m := reChildLine.FindStringSubmatch(line); m != nil {
			if i := len(sas) - 1; i >= 0 {
				c := childSA{
					name: m[1], id: m[2], state: m[3], reqid: "",
					bytesIn: unknown, bytesOut: unknown, packetsIn: unknown, packetsOut: unknown,
					useIn: unknown, useOut: unknown, rekeyIn: unknown, installed: unknown,
				}
				if r := reReqid.FindStringSubmatch(m[4]); r != nil {
					c.reqid = r[1]
				}
				sas[i].children = append(sas[i].children, c)
			}
			continue
		}
		if m := reChildData.FindStringSubmatch(line); m != nil {
			i := len(sas) - 1
			if i < 0 {
				continue
			}
			for k := range sas[i].children {
				c := &sas[i].children[k]
				if c.id != m[2] {
					continue
				}
				c.bytesIn, c.packetsIn, c.useIn = parseTraffic(reBytesIn, line)
				c.bytesOut, c.packetsOut, c.useOut = parseTraffic(reBytesOut, line)
				c.rekeyIn = spanSeconds(reRekey, line)
			}
		}
	}
	if !inSAs {
		return nil, errors.New("not a statusall output")
	}
	return sas, nil
}

type limitedBuffer struct {
	buf  bytes.Buffer
	full bool
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	if l.buf.Len()+len(p) > maxOutput {
		l.full = true
		return 0, io.ErrShortWrite
	}
	return l.buf.Write(p)
}

// runStatusall runs `<command> statusall` without a shell, with fixed
// arguments, a timeout and a capped output. Stderr is dropped.
func runStatusall(ctx context.Context, command string, timeout time.Duration) ([]byte, error) {
	path, err := exec.LookPath(command)
	if err != nil {
		return nil, &sourceError{kind: "command_missing"}
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var out limitedBuffer
	cmd := exec.CommandContext(ctx, path, "statusall")
	cmd.Stdout = &out
	cmd.WaitDelay = time.Second
	if err := cmd.Run(); err != nil {
		switch {
		case errors.Is(ctx.Err(), context.DeadlineExceeded):
			return nil, &sourceError{kind: "timeout"}
		case out.full:
			return nil, &sourceError{kind: "output_too_large"}
		}
		return nil, &sourceError{kind: "command_failed"}
	}
	return out.buf.Bytes(), nil
}
