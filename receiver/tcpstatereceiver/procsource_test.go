// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package tcpstatereceiver

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fixtureRoot holds invented /proc files: a made-up TCP table with documentation addresses.
const fixtureRoot = "testdata/invented-proc"

func countByState(socks []socket) map[string]int {
	counts := map[string]int{}
	for _, s := range socks {
		counts[s.state]++
	}
	return counts
}

// copyFixture copies the fixture files named in keep into a new root, so a test can leave one out.
func copyFixture(t *testing.T, keep ...string) string {
	t.Helper()
	root := t.TempDir()
	for _, rel := range keep {
		data, err := os.ReadFile(filepath.Join(fixtureRoot, rel))
		require.NoError(t, err)
		dst := filepath.Join(root, rel)
		require.NoError(t, os.MkdirAll(filepath.Dir(dst), 0o750))
		require.NoError(t, os.WriteFile(dst, data, 0o600))
	}
	return root
}

const (
	tcpFile   = "net/tcp"
	tcp6File  = "net/tcp6"
	rangeFile = "sys/net/ipv4/ip_local_port_range"
)

func TestProcSource_FixtureGivesCountsPerStateAndPorts(t *testing.T) {
	src := &procSource{root: fixtureRoot}

	socks, err := src.sockets()

	require.NoError(t, err)
	assert.Equal(t, map[string]int{"listen": 3, "established": 3, "time_wait": 1, "close_wait": 1}, countByState(socks))
	ports := map[uint16]int{}
	for _, s := range socks {
		ports[s.port]++
	}
	assert.Equal(t, 2, ports[40000], "a port in two sockets stays two sockets here; the scraper counts it once")
	assert.Equal(t, 1, ports[40002], "the IPv6 socket is read")
	assert.Equal(t, 2, ports[22], "the IPv4 and the IPv6 listener")
}

func TestProcSource_MissingTcp6_GivesTheIPv4Counts(t *testing.T) {
	src := &procSource{root: copyFixture(t, tcpFile, rangeFile)}

	socks, err := src.sockets()

	require.NoError(t, err)
	assert.Equal(t, map[string]int{"listen": 2, "established": 2, "time_wait": 1, "close_wait": 1}, countByState(socks))
}

func TestProcSource_UnreadableTcp6_IsAnError(t *testing.T) {
	root := copyFixture(t, tcpFile, rangeFile)
	require.NoError(t, os.Mkdir(filepath.Join(root, tcp6File), 0o750), "a directory cannot be read as a file")
	src := &procSource{root: root}

	_, err := src.sockets()

	assert.Error(t, err)
}

func TestProcSource_MissingTcp_IsAnError(t *testing.T) {
	src := &procSource{root: copyFixture(t, tcp6File, rangeFile)}

	_, err := src.sockets()

	assert.Error(t, err)
}

func TestProcSource_RangeFile(t *testing.T) {
	src := &procSource{root: fixtureRoot}

	first, last, err := src.portRange()

	require.NoError(t, err)
	assert.Equal(t, 32768, first)
	assert.Equal(t, 60999, last)
	assert.Equal(t, 28232, last-first+1, "the range size the metric reports")
}

func TestProcSource_UnreadableRangeFile_IsAnError(t *testing.T) {
	root := copyFixture(t, tcpFile, tcp6File)
	require.NoError(t, os.MkdirAll(filepath.Join(root, rangeFile), 0o750), "a directory cannot be read as a file")
	src := &procSource{root: root}

	_, _, err := src.portRange()

	assert.Error(t, err)
}

func TestParseRange(t *testing.T) {
	cases := []struct {
		name        string
		text        string
		first, last int
		wantErr     bool
	}{
		{name: "tab", text: "32768\t60999\n", first: 32768, last: 60999},
		{name: "space", text: "32768 60999", first: 32768, last: 60999},
		{name: "one port", text: "5000 5000\n", first: 5000, last: 5000},
		{name: "empty", text: "", wantErr: true},
		{name: "one number", text: "32768\n", wantErr: true},
		{name: "three numbers", text: "1 2 3\n", wantErr: true},
		{name: "not numbers", text: "low high\n", wantErr: true},
		{name: "reversed", text: "60999 32768\n", wantErr: true},
		{name: "zero", text: "0 100\n", wantErr: true},
		{name: "above 65535", text: "100 70000\n", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			first, last, err := parseRange(tc.text)

			if tc.wantErr {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.first, first)
			assert.Equal(t, tc.last, last)
		})
	}
}

func TestParseProcTCP_StateCodes(t *testing.T) {
	want := map[string]string{
		"01": "established", "02": "syn_sent", "03": "syn_recv", "04": "fin_wait1", "05": "fin_wait2",
		"06": "time_wait", "07": "close", "08": "close_wait", "09": "last_ack", "0A": "listen", "0B": "closing",
		"0C": "syn_recv", "FF": "unknown",
	}
	for code, state := range want {
		t.Run(code, func(t *testing.T) {
			line := "   0: 010200C0:1F90 016433C6:01BB " + code + " 00000000:00000000 00:00000000 00000000     0        0 1 1 0\n"

			socks := parseProcTCP([]byte("  sl  local_address rem_address   st\n" + line))

			require.Len(t, socks, 1)
			assert.Equal(t, state, socks[0].state)
			assert.Equal(t, uint16(0x1F90), socks[0].port)
		})
	}
}

func TestParseProcTCP_SkipsMalformedLines(t *testing.T) {
	data := "  sl  local_address rem_address   st\n" +
		"garbage\n" +
		"   0: 010200C0:ZZZZ 016433C6:01BB 01 0\n" + // port is not hex
		"   1: 010200C0:1F90 016433C6:01BB QQ 0\n" + // state is not hex
		"   2: 010200C0 016433C6:01BB 01 0\n" + // no port
		"   3: 010200C0:1F90 016433C6:01BB 01 0\n" + // the one good line
		"\n"

	socks := parseProcTCP([]byte(data))

	require.Len(t, socks, 1)
	assert.Equal(t, "established", socks[0].state)
}

func TestParseProcTCP_NewSynRecvCountsAsSynRecv(t *testing.T) {
	data := "  sl  local_address rem_address   st\n" +
		"   0: 010200C0:1F90 016433C6:01BB 0C 0\n" + // kernel state NEW_SYN_RECV
		"   1: 010200C0:1F91 016433C6:01BB 03 0\n" + // kernel state SYN_RECV
		"   2: 010200C0:1F92 016433C6:01BB 7F 0\n" // a code that no kernel table has

	socks := parseProcTCP([]byte(data))

	assert.Equal(t, map[string]int{"syn_recv": 2, "unknown": 1}, countByState(socks))
}

// tableOf builds a /proc/net/tcp style table: a header and n lines of equal length.
func tableOf(n int) (table string, headerLen, lineLen int) {
	header := "  sl  local_address rem_address   st\n"
	line := "   0: 010200C0:1F90 016433C6:01BB 01 0\n"
	return header + strings.Repeat(line, n), len(header), len(line)
}

func writeTable(t *testing.T, root, rel, content string) {
	t.Helper()
	dst := filepath.Join(root, rel)
	require.NoError(t, os.MkdirAll(filepath.Dir(dst), 0o750))
	require.NoError(t, os.WriteFile(dst, []byte(content), 0o600))
}

func TestProcSource_TableLargerThanTheCap_IsCutAtALineAndFlagged(t *testing.T) {
	table, headerLen, lineLen := tableOf(5)
	root := t.TempDir()
	writeTable(t, root, tcpFile, table)
	src := &procSource{root: root, tableLimit: int64(headerLen + 2*lineLen + lineLen/2)}

	socks, err := src.sockets()

	require.NoError(t, err)
	assert.Len(t, socks, 2, "the cut line is dropped, not parsed half")
	assert.True(t, src.tableTruncated())
}

func TestProcSource_TableAtTheCap_IsNotFlagged(t *testing.T) {
	table, _, _ := tableOf(5)
	root := t.TempDir()
	writeTable(t, root, tcpFile, table)
	src := &procSource{root: root, tableLimit: int64(len(table))}

	socks, err := src.sockets()

	require.NoError(t, err)
	assert.Len(t, socks, 5)
	assert.False(t, src.tableTruncated())
}

func TestProcSource_Tcp6LargerThanTheCap_IsFlaggedAndTheFlagClearsOnTheNextRead(t *testing.T) {
	small, _, _ := tableOf(1)
	big, headerLen, lineLen := tableOf(5)
	root := t.TempDir()
	writeTable(t, root, tcpFile, small)
	writeTable(t, root, tcp6File, big)
	src := &procSource{root: root, tableLimit: int64(headerLen + 2*lineLen)}

	socks, err := src.sockets()
	require.NoError(t, err)
	assert.Len(t, socks, 1+2)
	assert.True(t, src.tableTruncated())

	writeTable(t, root, tcp6File, small)
	_, err = src.sockets()
	require.NoError(t, err)
	assert.False(t, src.tableTruncated(), "a good read clears the flag")
}

func TestProcSource_DefaultTableCapIs64MiB(t *testing.T) {
	assert.Equal(t, int64(64<<20), (&procSource{}).tableCap())
}

func TestProcSource_RangeFileLargerThanItsCap_IsAnError(t *testing.T) {
	root := t.TempDir()
	writeTable(t, root, rangeFile, "32768\t60999\n"+strings.Repeat(" ", maxRangeBytes))
	src := &procSource{root: root}

	_, _, err := src.portRange()

	assert.Error(t, err)
}
