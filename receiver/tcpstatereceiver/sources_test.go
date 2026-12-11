// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package tcpstatereceiver

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestSources_RunNoCommand scans the non-test sources: nothing imports os/exec, and no code or
// string names a command line tool that lists sockets. Both tables are read in process.
func TestSources_RunNoCommand(t *testing.T) {
	files, err := filepath.Glob("*.go")
	require.NoError(t, err)
	require.NotEmpty(t, files)
	scanned := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		scanned++
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, f, nil, parser.ImportsOnly)
		require.NoError(t, err, f)
		for _, imp := range file.Imports {
			assert.NotEqual(t, `"os/exec"`, imp.Path.Value, "%s imports os/exec", f)
		}
		body, err := os.ReadFile(f)
		require.NoError(t, err, f)
		code := stripComments(string(body))
		for _, tool := range []string{"lsof", "netstat", "\"ss\"", "\"ss ", " ss -"} {
			assert.NotContains(t, code, tool, "%s names the command %s", f, tool)
		}
	}
	assert.Positive(t, scanned)
}

// stripComments removes // comment text, so documentation may say what the receiver does not run.
func stripComments(src string) string {
	var out []string
	for _, line := range strings.Split(src, "\n") {
		if i := strings.Index(line, "//"); i >= 0 {
			line = line[:i]
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}
