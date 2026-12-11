// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package smartreceiver

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// camSources returns the text of the non-test files of the FreeBSD transport.
func camSources(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	for file, text := range productionSources(t, ".") {
		base := filepath.Base(file)
		if strings.HasSuffix(base, "_freebsd.go") || strings.HasPrefix(base, "cam_") {
			out[file] = text
		}
	}
	require.NotEmpty(t, out)
	return out
}

func TestSource_TheFreeBSDTransportHasItsFiles(t *testing.T) {
	var names []string
	for file := range camSources(t) {
		names = append(names, filepath.Base(file))
	}

	assert.Subset(t, names, []string{
		"bus_freebsd.go", "sata_freebsd.go", "ioctl_freebsd.go", "cam_structs.go", "cam_transport.go", "cam_discover.go",
	})
}

func TestSource_TheFreeBSDTransportUsesInProcessIoctlCallsOnlyAndNoExec(t *testing.T) {
	for file, text := range camSources(t) {
		for _, banned := range []string{
			`"os/exec"`, "exec.Command", "exec.LookPath", "os.StartProcess", "syscall.Exec", "syscall.ForkExec",
			"unix.Exec", "unix.ForkExec", `import "C"`, "syscall.Syscall", "/bin/sh", "smartctl",
		} {
			assert.NotContains(t, text, banned, file)
		}
	}
}

func TestSource_EveryIoctlOfTheFreeBSDTransportGoesThroughUnixSyscall(t *testing.T) {
	text := camSources(t)
	var calls int
	for file, src := range text {
		calls += strings.Count(src, "unix.Syscall(")
		if strings.Contains(src, "unix.Syscall(") {
			assert.Contains(t, src, "unix.Syscall(unix.SYS_IOCTL", file, "the one system call is ioctl")
			assert.Equal(t, strings.Count(src, "unix.Syscall("), strings.Count(src, "unix.Syscall(unix.SYS_IOCTL"), file)
		}
	}

	assert.Equal(t, 1, calls, "one place issues the ioctl")
}

func TestSource_TheSenderChecksTheRequestRightBeforeTheIoctl(t *testing.T) {
	var sata string
	for file, src := range camSources(t) {
		if filepath.Base(file) == "sata_freebsd.go" {
			sata = src
		}
	}
	require.NotEmpty(t, sata)

	verify := strings.Index(sata, "camVerifyATA(")
	ioctl := strings.Index(sata, "l.ioctl(")

	assert.Greater(t, verify, 0)
	assert.Greater(t, ioctl, verify, "the check comes first")
}

func TestSource_NoSmartctlAnywhereInTheReceiverCode(t *testing.T) {
	for file, text := range productionSources(t, ".") {
		assert.NotContains(t, text, "smartctl", file)
	}
}
