// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

//go:build unix

// cspell:ignore macos
package macoslogstreamreceiver

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeCommand writes an invented log command: it prints its process id and then sleeps.
func fakeCommand(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "log")
	require.NoError(t, os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o700))
	return path
}

func TestExecLog_CancelEndsTheChild(t *testing.T) {
	for name, body := range map[string]string{
		"obeys the signal":   `echo "$$"; exec sleep 60`,
		"ignores the signal": `trap "" TERM; echo "$$"; while :; do sleep 1 >/dev/null 2>&1; done`,
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			p, err := execStarter(fakeCommand(t, body), 200*time.Millisecond)(ctx, []string{"stream"}, ignore)
			require.NoError(t, err)
			buffer := make([]byte, 64)
			n, err := p.output.Read(buffer)
			require.NoError(t, err)
			pid, err := strconv.Atoi(strings.TrimSpace(string(buffer[:n])))
			require.NoError(t, err)

			cancel()
			_, _ = io.Copy(io.Discard, p.output) // a killed child may end the read with a closed pipe
			require.Error(t, p.wait())

			assert.ErrorIs(t, syscall.Kill(pid, 0), syscall.ESRCH)
		})
	}
}

func ignore(string) bool { return false }

func TestExecLog_KeepsStderrOutOfTheOutput(t *testing.T) {
	var seen []string
	notice := func(l string) bool { seen = append(seen, l); return strings.HasPrefix(l, "===") }
	p, err := execStarter(fakeCommand(t, `echo "$@"; echo "=== invented notice" >&2; echo "invented bad predicate" >&2; exit 64`), time.Second)(t.Context(), []string{"show", "--style", "ndjson"}, notice)
	require.NoError(t, err)

	out, err := io.ReadAll(p.output)
	require.NoError(t, err)
	err = p.wait()

	assert.Equal(t, "show --style ndjson\n", string(out))
	assert.ErrorContains(t, err, "exit status 64: invented bad predicate")
	assert.NotContains(t, err.Error(), "invented notice")
	assert.Equal(t, []string{"=== invented notice", "invented bad predicate"}, seen)
}

func TestExecLog_StderrInTheErrorIsBounded(t *testing.T) {
	p, err := execStarter(fakeCommand(t, `i=0; while [ $i -lt 400 ]; do echo "invented error line $i xxxxxxxxxxxxxxxxxxxx" >&2; i=$((i+1)); done; exit 1`), time.Second)(t.Context(), nil, ignore)
	require.NoError(t, err)
	_, err = io.ReadAll(p.output)
	require.NoError(t, err)

	err = p.wait()

	require.Error(t, err)
	assert.Less(t, len(err.Error()), stderrKept+100)
	assert.Contains(t, err.Error(), "invented error line 399")
}

func TestStderr_ALongLineIsSplitWithoutLoss(t *testing.T) {
	var got strings.Builder
	s := &stderrLines{notice: func(l string) bool { got.WriteString(l); return true }}
	long := strings.Repeat("abcdefg", 1000)

	_, err := s.Write([]byte(long + "\n"))

	require.NoError(t, err)
	assert.Equal(t, long, got.String())
}

func TestExecLog_AnExitedChildLosesNothingToASlowReader(t *testing.T) {
	p, err := execStarter(fakeCommand(t, `i=0; while [ $i -lt 150 ]; do echo "invented $i"; i=$((i+1)); done`), 50*time.Millisecond)(t.Context(), []string{"show"}, ignore)
	require.NoError(t, err)
	lines := 0

	require.NoError(t, readLines(p.output, 1024, func([]byte, bool) {
		if lines == 0 {
			time.Sleep(500 * time.Millisecond)
		}
		lines++
	}))

	require.NoError(t, p.wait())
	assert.Equal(t, 150, lines)
}

func TestExecLog_AMissingCommandFailsToStart(t *testing.T) {
	_, err := execStarter(filepath.Join(t.TempDir(), "absent"), time.Second)(t.Context(), nil, ignore)

	assert.Error(t, err)
}

func TestSource_TheLogCommandIsTheOnlyExecutedCommand(t *testing.T) {
	assert.Equal(t, "/usr/bin/log", logPath)
	files, err := filepath.Glob("*.go")
	require.NoError(t, err)
	var executed []string
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		set := token.NewFileSet()
		file, err := parser.ParseFile(set, name, nil, 0)
		require.NoError(t, err)
		ast.Inspect(file, func(node ast.Node) bool {
			selector, ok := node.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if pkg, ok := selector.X.(*ast.Ident); ok && (pkg.Name == "exec" && strings.HasPrefix(selector.Sel.Name, "Command") ||
				selector.Sel.Name == "StartProcess" || pkg.Name == "syscall" && strings.Contains(selector.Sel.Name, "Exec")) {
				executed = append(executed, name+":"+selector.Sel.Name)
			}
			return true
		})
	}
	assert.Equal(t, []string{"child.go:CommandContext"}, executed)
	source, err := os.ReadFile("factory.go")
	require.NoError(t, err)
	assert.Contains(t, string(source), "execStarter(logPath")
}
