// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// cspell:ignore macos nosec

package macoslogstreamreceiver

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

// logPath is absolute so that a root daemon never takes another `log` from its PATH.
const logPath = "/usr/bin/log"

const (
	// stderrKept bounds the end of stderr that an exit error carries.
	stderrKept    = 2048
	stderrLineMax = 4096
)

// process is a running log command. output must be read to its end before wait is called.
type process struct {
	output io.Reader
	wait   func() error
}

// starter starts the log command with args; canceling ctx ends the child. notice
// gets each line of stderr and reports whether it handled it.
type starter func(ctx context.Context, args []string, notice func(string) bool) (*process, error)

// execStarter runs path. The child stays in the collector's process group, so
// that a service manager which ends the group also ends the child.
func execStarter(path string, grace time.Duration) starter {
	return func(ctx context.Context, args []string, notice func(string) bool) (*process, error) {
		cmd := exec.CommandContext(ctx, path, args...) // #nosec G204 -- fixed path; the predicate comes from the collector config
		cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
		cmd.WaitDelay = grace
		diagnostics := &stderrLines{notice: notice}
		cmd.Stderr = diagnostics
		// A pipe read by the caller: a slow reader holds the child back and loses nothing.
		output, err := cmd.StdoutPipe()
		if err != nil {
			return nil, fmt.Errorf("pipe for %s: %w", path, err)
		}
		if err := cmd.Start(); err != nil {
			return nil, fmt.Errorf("start %s: %w", path, err)
		}
		return &process{output: output, wait: func() error { return diagnostics.annotate(cmd.Wait()) }}, nil
	}
}

// stderrLines splits stderr into lines and keeps the end of those that notice leaves.
type stderrLines struct {
	notice     func(string) bool
	line, kept []byte
}

// Write takes the next part of stderr; exec calls it from one goroutine.
func (s *stderrLines) Write(part []byte) (int, error) {
	for _, b := range part {
		if b != '\n' {
			s.line = append(s.line, b)
		}
		if b == '\n' || len(s.line) == stderrLineMax {
			s.flush()
		}
	}
	return len(part), nil
}

func (s *stderrLines) flush() {
	if text := string(bytes.TrimSpace(s.line)); text != "" && !s.notice(text) {
		s.kept = append(s.kept, text+"\n"...)
		s.kept = s.kept[max(0, len(s.kept)-stderrKept):]
	}
	s.line = s.line[:0]
}

// annotate adds what stderr said to an exit error; call it after the command was waited for.
func (s *stderrLines) annotate(err error) error {
	s.flush()
	if text := strings.TrimSpace(string(s.kept)); err != nil && text != "" {
		return fmt.Errorf("%w: %s", err, text)
	}
	return err
}
