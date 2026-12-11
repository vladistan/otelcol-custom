// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package ipsecreceiver

import (
	"encoding/binary"
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/pdata/pmetric"
)

// All names, addresses and tokens in these tests are invented.

func encKV(k, v string) []byte {
	b := append([]byte{elKeyValue, byte(len(k))}, k...)
	b = binary.BigEndian.AppendUint16(b, uint16(len(v)))
	return append(b, v...)
}

func encStart(k string) []byte { return append([]byte{elSectionStart, byte(len(k))}, k...) }
func encEnd() []byte           { return []byte{elSectionEnd} }

func encList(k string, items ...string) []byte {
	b := append([]byte{elListStart, byte(len(k))}, k...)
	for _, it := range items {
		b = append(b, elListItem)
		b = binary.BigEndian.AppendUint16(b, uint16(len(it)))
		b = append(b, it...)
	}
	return append(b, elListEnd)
}

func cat(parts ...[]byte) []byte {
	var out []byte
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func frame(typ byte, name string, msg []byte) []byte {
	body := []byte{typ}
	if typ == pktEvent {
		body = append(body, byte(len(name)))
		body = append(body, name...)
	}
	body = append(body, msg...)
	return append(binary.BigEndian.AppendUint32(nil, uint32(len(body))), body...)
}

// eventAlpha is a list-sa event for one connection with two child SAs.
func eventAlpha() []byte {
	child := func(key, id, state string, in, out string) []byte {
		return cat(encStart(key),
			encKV("name", "alpha-net"), encKV("uniqueid", id), encKV("reqid", "1"), encKV("state", state),
			encKV("bytes-in", in), encKV("packets-in", "7"), encKV("use-in", "4"),
			encKV("bytes-out", out), encKV("packets-out", "9"), encKV("use-out", "6"),
			encKV("rekey-time", "900"), encKV("install-time", "120"),
			encKV("secret", "TOKENVALUE1"), // pragma: allowlist secret
			encEnd())
	}
	return cat(
		encStart("alpha"),
		encKV("uniqueid", "3"), encKV("version", "2"), encKV("state", "ESTABLISHED"),
		encKV("established", "7200"), encKV("rekey-time", "1800"), encKV("reauth-time", "18000"),
		encKV("eap-password", "TOKENVALUE2"), // pragma: allowlist secret
		encStart("child-sas"),
		child("alpha-net-7", "7", "INSTALLED", "1000", "2000"),
		child("alpha-net-8", "8", "INSTALLED", "300", "400"),
		encEnd(), encEnd())
}

// fakeVici serves one client: it confirms the registration, then sends the
// events and the response. A nil events list sends only the response.
func fakeVici(t *testing.T, events [][]byte, mutate func(net.Conn)) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "vici")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	path := filepath.Join(dir, "charon.vici")
	ln, err := net.Listen("unix", path)
	require.NoError(t, err)
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go serve(conn, events, mutate)
		}
	}()
	return path
}

func serve(conn net.Conn, events [][]byte, mutate func(net.Conn)) {
	defer func() { _ = conn.Close() }()
	if mutate != nil {
		mutate(conn)
		return
	}
	if typ, _, _, err := readPacket(conn); err != nil || typ != pktEvtRegister {
		return
	}
	_, _ = conn.Write(frame(pktEvtConfirm, "", nil))
	if typ, _, _, err := readPacket(conn); err != nil || typ != pktCmdRequest {
		return
	}
	for _, e := range events {
		_, _ = conn.Write(frame(pktEvent, listSAEventName, e))
	}
	_, _ = conn.Write(frame(pktCmdResponse, "", nil))
}

func fixtureText(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "statusall58.txt"))
	require.NoError(t, err)
	return string(b)
}

// points returns the data points of a metric by name from one batch.
func points(t *testing.T, md pmetric.Metrics, name string) []pmetric.NumberDataPoint {
	t.Helper()
	ms := md.ResourceMetrics().At(0).ScopeMetrics().At(0).Metrics()
	for i := 0; i < ms.Len(); i++ {
		if ms.At(i).Name() != name {
			continue
		}
		var dps pmetric.NumberDataPointSlice
		if ms.At(i).Type() == pmetric.MetricTypeSum {
			dps = ms.At(i).Sum().DataPoints()
		} else {
			dps = ms.At(i).Gauge().DataPoints()
		}
		out := make([]pmetric.NumberDataPoint, dps.Len())
		for j := range out {
			out[j] = dps.At(j)
		}
		return out
	}
	return nil
}

func attr(dp pmetric.NumberDataPoint, k string) string {
	v, _ := dp.Attributes().Get(k)
	return v.Str()
}
