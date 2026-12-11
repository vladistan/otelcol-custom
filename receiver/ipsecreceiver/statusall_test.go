// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package ipsecreceiver

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseStatusallReadsSAsAndChildren(t *testing.T) {
	sas, err := parseStatusall(fixtureText(t))
	require.NoError(t, err)
	require.Len(t, sas, 3)

	alpha := sas[0]
	assert.Equal(t, "alpha", alpha.conn)
	assert.Equal(t, "3", alpha.id)
	assert.Equal(t, "ESTABLISHED", alpha.state)
	assert.Equal(t, "1", alpha.version)
	assert.EqualValues(t, 7200, alpha.age)
	assert.EqualValues(t, 5*3600, alpha.reauthIn)
	assert.EqualValues(t, unknown, alpha.rekeyIn)
	require.Len(t, alpha.children, 6)
	first := alpha.children[0]
	assert.Equal(t, "INSTALLED", first.state)
	assert.Equal(t, "1", first.reqid)
	assert.EqualValues(t, 1000, first.bytesIn)
	assert.EqualValues(t, 10, first.packetsIn)
	assert.EqualValues(t, 5, first.useIn)
	assert.EqualValues(t, 2000, first.bytesOut)
	assert.EqualValues(t, 180, first.useOut)
	assert.EqualValues(t, 2400, first.rekeyIn)
	assert.Equal(t, "REKEYED", alpha.children[5].state)
	assert.EqualValues(t, 0, alpha.children[5].bytesIn)

	beta := sas[1]
	assert.Equal(t, "CONNECTING", beta.state)
	assert.Empty(t, beta.children)

	gamma := sas[2]
	assert.EqualValues(t, 30, gamma.age)
	assert.EqualValues(t, 3*3600, gamma.rekeyIn)
	require.Len(t, gamma.children, 1)
	assert.EqualValues(t, unknown, gamma.children[0].useIn)
	assert.EqualValues(t, 3, gamma.children[0].packetsIn)
	assert.EqualValues(t, 86400, gamma.children[0].useOut)
}

func TestParseStatusallRejectsOtherText(t *testing.T) {
	_, err := parseStatusall("command not found\n")
	assert.Error(t, err)
}

func TestParseStatusallEmptySAListIsValid(t *testing.T) {
	sas, err := parseStatusall("Connections:\nSecurity Associations (0 up, 0 connecting):\n  none\n")
	require.NoError(t, err)
	assert.Empty(t, sas)
}

func script(t *testing.T, body string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell script stand-in for the ipsec binary")
	}
	p := filepath.Join(t.TempDir(), "ipsec")
	require.NoError(t, os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o700))
	return p
}

func TestRunStatusallPassesFixedArgument(t *testing.T) {
	p := script(t, `[ "$1" = statusall ] && [ $# -eq 1 ] && echo ok`)
	out, err := runStatusall(context.Background(), p, 2*time.Second)
	require.NoError(t, err)
	assert.Equal(t, "ok\n", string(out))
}

func TestRunStatusallMissingCommand(t *testing.T) {
	_, err := runStatusall(context.Background(), filepath.Join(t.TempDir(), "absent"), time.Second)
	require.Error(t, err)
	assert.Equal(t, "command_missing", err.Error())
}

func TestRunStatusallTimeoutAndFailureHideOutput(t *testing.T) {
	slow := script(t, "exec sleep 5")
	_, err := runStatusall(context.Background(), slow, 100*time.Millisecond)
	assert.Equal(t, "timeout", err.Error())

	bad := script(t, "echo TOKENVALUE5; exit 3") // pragma: allowlist secret
	// A long limit: on a loaded machine the shell may need more than a second to start and exit.
	_, err = runStatusall(context.Background(), bad, 30*time.Second)
	assert.Equal(t, "command_failed", err.Error())
}
