// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package ipsecreceiver

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"os"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Packet types of the vici protocol.
const (
	pktCmdRequest   = 0
	pktCmdResponse  = 1
	pktCmdUnknown   = 2
	pktEvtRegister  = 3
	pktEvtConfirm   = 5
	pktEvtUnknown   = 6
	pktEvent        = 7
	elSectionStart  = 1
	elSectionEnd    = 2
	elKeyValue      = 3
	elListStart     = 4
	elListItem      = 5
	elListEnd       = 6
	maxPacket       = 8 << 20
	maxDepth        = 16
	listSAEventName = "list-sa"
)

// section is a decoded vici message: key values, lists and nested sections.
type section struct {
	values map[string]string
	lists  map[string][]string
	subs   map[string]*section
}

func newSection() *section {
	return &section{values: map[string]string{}, lists: map[string][]string{}, subs: map[string]*section{}}
}

func (s *section) sortedSubs() []string {
	keys := make([]string, 0, len(s.subs))
	for k := range s.subs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// secretish reports whether a key may hold a secret. Such keys are dropped
// while decoding, so their values never reach memory the receiver reads from.
func secretish(key string) bool {
	k := strings.ToLower(key)
	for _, frag := range []string{"secret", "psk", "passw", "private", "token"} {
		if strings.Contains(k, frag) {
			return true
		}
	}
	for _, word := range strings.FieldsFunc(k, func(r rune) bool { return r == '-' || r == '_' || r == ' ' }) {
		if word == "key" || word == "keys" {
			return true
		}
	}
	return false
}

var errProtocol = &sourceError{kind: "protocol"}

// decodeMessage decodes the element stream of one vici message.
func decodeMessage(b []byte) (*section, error) {
	root := newSection()
	stack := []*section{root}
	var listName string
	var listItems []string
	inList := false
	i := 0
	readName := func() (string, bool) {
		if i >= len(b) {
			return "", false
		}
		n := int(b[i])
		if i+1+n > len(b) {
			return "", false
		}
		s := string(b[i+1 : i+1+n])
		i += 1 + n
		return s, true
	}
	for i < len(b) {
		t := b[i]
		i++
		top := stack[len(stack)-1]
		switch {
		case t == elSectionStart && !inList:
			name, ok := readName()
			if !ok || len(stack) >= maxDepth {
				return nil, errProtocol
			}
			sub := newSection()
			if !secretish(name) {
				top.subs[name] = sub
			}
			stack = append(stack, sub)
		case t == elSectionEnd && !inList:
			if len(stack) == 1 {
				return nil, errProtocol
			}
			stack = stack[:len(stack)-1]
		case t == elKeyValue && !inList:
			name, ok := readName()
			if !ok || i+2 > len(b) {
				return nil, errProtocol
			}
			n := int(binary.BigEndian.Uint16(b[i:]))
			if i+2+n > len(b) {
				return nil, errProtocol
			}
			if !secretish(name) {
				top.values[name] = string(b[i+2 : i+2+n])
			}
			i += 2 + n
		case t == elListStart && !inList:
			name, ok := readName()
			if !ok {
				return nil, errProtocol
			}
			inList, listName, listItems = true, name, nil
		case t == elListItem && inList:
			if i+2 > len(b) {
				return nil, errProtocol
			}
			n := int(binary.BigEndian.Uint16(b[i:]))
			if i+2+n > len(b) {
				return nil, errProtocol
			}
			listItems = append(listItems, string(b[i+2:i+2+n]))
			i += 2 + n
		case t == elListEnd && inList:
			if !secretish(listName) {
				top.lists[listName] = listItems
			}
			inList = false
		default:
			return nil, errProtocol
		}
	}
	if len(stack) != 1 || inList {
		return nil, errProtocol
	}
	return root, nil
}

func writePacket(conn net.Conn, typ byte, name string) error {
	body := []byte{typ}
	if name != "" {
		body = append(body, byte(len(name)))
		body = append(body, name...)
	}
	buf := binary.BigEndian.AppendUint32(nil, uint32(len(body)))
	_, err := conn.Write(append(buf, body...))
	return err
}

// readPacket returns the type, the event name (events only) and the message.
func readPacket(conn net.Conn) (byte, string, []byte, error) {
	var hdr [4]byte
	if _, err := io.ReadFull(conn, hdr[:]); err != nil {
		return 0, "", nil, err
	}
	n := binary.BigEndian.Uint32(hdr[:])
	if n < 1 || n > maxPacket {
		return 0, "", nil, errProtocol
	}
	body := make([]byte, n)
	if _, err := io.ReadFull(conn, body); err != nil {
		return 0, "", nil, err
	}
	typ, rest := body[0], body[1:]
	if typ != pktEvent {
		return typ, "", rest, nil
	}
	if len(rest) < 1 || int(rest[0])+1 > len(rest) {
		return 0, "", nil, errProtocol
	}
	l := int(rest[0])
	return typ, string(rest[1 : 1+l]), rest[1+l:], nil
}

// classifyDial maps a dial error to a short reason.
func classifyDial(err error) *sourceError {
	kind := "socket_error"
	switch {
	case errors.Is(err, os.ErrPermission):
		kind = "permission_denied"
	case errors.Is(err, os.ErrNotExist):
		kind = "socket_missing"
	case errors.Is(err, syscall.ECONNREFUSED):
		kind = "socket_refused"
	case errors.Is(err, os.ErrDeadlineExceeded):
		kind = "timeout"
	}
	return &sourceError{kind: kind, dial: true}
}

// isDialFailure reports that the socket could not be opened, the only case that allows the command fallback.
func isDialFailure(err error) bool {
	var se *sourceError
	return errors.As(err, &se) && se.dial
}

// fetchViciSAs registers for list-sa events, sends list-sas and collects the
// events until the command response. It sends no other command.
func fetchViciSAs(ctx context.Context, path string, timeout time.Duration) ([]ikeSA, error) {
	d := net.Dialer{Timeout: timeout}
	conn, err := d.DialContext(ctx, "unix", path)
	if err != nil {
		return nil, classifyDial(err)
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(timeout))

	if err := writePacket(conn, pktEvtRegister, listSAEventName); err != nil {
		return nil, classifyIO(err)
	}
	typ, _, _, err := readPacket(conn)
	if err != nil {
		return nil, classifyIO(err)
	}
	if typ != pktEvtConfirm {
		return nil, errProtocol
	}
	if err := writePacket(conn, pktCmdRequest, "list-sas"); err != nil {
		return nil, classifyIO(err)
	}
	var sas []ikeSA
	for {
		typ, name, msg, err := readPacket(conn)
		if err != nil {
			return nil, classifyIO(err)
		}
		switch typ {
		case pktEvent:
			if name != listSAEventName {
				continue
			}
			root, err := decodeMessage(msg)
			if err != nil {
				return nil, err
			}
			sas = append(sas, ikesFromSection(root)...)
		case pktCmdResponse:
			return sas, nil
		default:
			return nil, errProtocol
		}
	}
}

func classifyIO(err error) error {
	if errors.Is(err, os.ErrDeadlineExceeded) {
		return &sourceError{kind: "timeout"}
	}
	var se *sourceError
	if errors.As(err, &se) {
		return se
	}
	return &sourceError{kind: "socket_error"}
}

func num(s string) int64 {
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil || v < 0 {
		return unknown
	}
	return v
}

func numOf(s *section, key string) int64 {
	if v, ok := s.values[key]; ok {
		return num(v)
	}
	return unknown
}

// ikesFromSection reads the allow-listed fields of a list-sa event: one
// section per connection holding the IKE SA and its child-sas.
func ikesFromSection(root *section) []ikeSA {
	var out []ikeSA
	for _, conn := range root.sortedSubs() {
		s := root.subs[conn]
		ike := ikeSA{
			conn: conn, id: s.values["uniqueid"], state: s.values["state"], version: s.values["version"],
			age: numOf(s, "established"), rekeyIn: numOf(s, "rekey-time"), reauthIn: numOf(s, "reauth-time"),
		}
		if cs := s.subs["child-sas"]; cs != nil {
			for _, key := range cs.sortedSubs() {
				c := cs.subs[key]
				child := childSA{
					name: c.values["name"], id: c.values["uniqueid"], reqid: c.values["reqid"], state: c.values["state"],
					bytesIn: numOf(c, "bytes-in"), bytesOut: numOf(c, "bytes-out"),
					packetsIn: numOf(c, "packets-in"), packetsOut: numOf(c, "packets-out"),
					useIn: numOf(c, "use-in"), useOut: numOf(c, "use-out"),
					rekeyIn: numOf(c, "rekey-time"), installed: numOf(c, "install-time"),
				}
				if child.name == "" {
					child.name = key
				}
				ike.children = append(ike.children, child)
			}
		}
		out = append(out, ike)
	}
	return out
}
