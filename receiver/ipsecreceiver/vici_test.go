// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package ipsecreceiver

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestViciListSAsReadsConnectionAndChildren(t *testing.T) {
	path := fakeVici(t, [][]byte{eventAlpha()}, nil)
	sas, err := fetchViciSAs(context.Background(), path, 2*time.Second)
	require.NoError(t, err)
	require.Len(t, sas, 1)
	ike := sas[0]
	assert.Equal(t, "alpha", ike.conn)
	assert.Equal(t, "ESTABLISHED", ike.state)
	assert.EqualValues(t, 7200, ike.age)
	assert.EqualValues(t, 1800, ike.rekeyIn)
	assert.EqualValues(t, 18000, ike.reauthIn)
	require.Len(t, ike.children, 2)
	assert.EqualValues(t, 1000, ike.children[0].bytesIn)
	assert.EqualValues(t, 2000, ike.children[0].bytesOut)
	assert.EqualValues(t, 4, ike.children[0].useIn)
	assert.EqualValues(t, 120, ike.children[0].installed)
}

func TestViciNoEventsGivesNoSAs(t *testing.T) {
	path := fakeVici(t, nil, nil)
	sas, err := fetchViciSAs(context.Background(), path, 2*time.Second)
	require.NoError(t, err)
	assert.Empty(t, sas)
}

func TestDecodeDropsSecretishKeys(t *testing.T) {
	msg := cat(encStart("c"), encKV("state", "ESTABLISHED"), encKV("psk", "TOKENVALUE3"), // pragma: allowlist secret
		encList("private-key-ids", "TOKENVALUE4"), encStart("eap-secret"), encKV("x", "y"), encEnd(), encEnd())
	root, err := decodeMessage(msg)
	require.NoError(t, err)
	c := root.subs["c"]
	assert.Equal(t, map[string]string{"state": "ESTABLISHED"}, c.values)
	assert.Empty(t, c.lists)
	assert.Empty(t, c.subs)
}

func TestDecodeRejectsMalformedMessages(t *testing.T) {
	good := cat(encStart("c"), encKV("a", "b"), encEnd())
	for name, msg := range map[string][]byte{
		"truncated value":   good[:len(good)-3],
		"unbalanced end":    encEnd(),
		"open section":      encStart("c"),
		"item outside list": {elListItem, 0, 1, 'x'},
		"unknown element":   {99},
	} {
		_, err := decodeMessage(msg)
		assert.Error(t, err, name)
	}
}

func TestViciRejectsUnknownEventRegistration(t *testing.T) {
	path := fakeVici(t, nil, func(c net.Conn) {
		_, _, _, _ = readPacket(c)
		_, _ = c.Write(frame(pktEvtUnknown, "", nil))
	})
	_, err := fetchViciSAs(context.Background(), path, 2*time.Second)
	require.Error(t, err)
	assert.Equal(t, "protocol", err.Error())
	assert.False(t, isDialFailure(err))
}

func TestViciOversizedPacketIsRefused(t *testing.T) {
	path := fakeVici(t, nil, func(c net.Conn) {
		_, _, _, _ = readPacket(c)
		_, _ = c.Write([]byte{0x7f, 0xff, 0xff, 0xff})
	})
	_, err := fetchViciSAs(context.Background(), path, 2*time.Second)
	assert.Equal(t, "protocol", err.Error())
}

func TestViciSilentServerTimesOut(t *testing.T) {
	path := fakeVici(t, nil, func(c net.Conn) { time.Sleep(time.Second) })
	_, err := fetchViciSAs(context.Background(), path, 100*time.Millisecond)
	require.Error(t, err)
	assert.Equal(t, "timeout", err.Error())
	assert.False(t, isDialFailure(err))
}

func TestMissingSocketIsADialFailure(t *testing.T) {
	_, err := fetchViciSAs(context.Background(), filepath.Join(t.TempDir(), "none"), time.Second)
	require.Error(t, err)
	assert.Equal(t, "socket_missing", err.Error())
	assert.True(t, isDialFailure(err))
}

func TestUnreadableSocketIsPermissionDenied(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory modes")
	}
	path := fakeVici(t, nil, nil)
	dir := filepath.Dir(path)
	require.NoError(t, os.Chmod(dir, 0o000))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	_, err := fetchViciSAs(context.Background(), path, time.Second)
	require.Error(t, err)
	assert.Equal(t, "permission_denied", err.Error())
	assert.True(t, isDialFailure(err))
}
