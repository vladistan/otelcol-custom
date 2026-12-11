// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package ipsecreceiver

import (
	"context"
	"errors"
	"time"
)

// runFunc runs the statusall command; tests replace it.
type runFunc func(ctx context.Context, command string, timeout time.Duration) ([]byte, error)

// gathered is the outcome of one read.
type gathered struct {
	sas    []ikeSA
	source string // the source that answered, or the last one tried
	err    error
	// viciDown is the fixed reason when the vici socket could not be opened,
	// whether or not the fallback then answered.
	viciDown string
}

// gather reads the SAs from vici first. Only when the socket cannot be opened
// and the fallback is on does it run the command.
func gather(ctx context.Context, cfg *Config, run runFunc) gathered {
	sas, err := fetchViciSAs(ctx, cfg.ViciSocket, cfg.Timeout)
	if err == nil {
		return gathered{sas: sas, source: sourceVici}
	}
	g := gathered{source: sourceVici, err: err}
	if !isDialFailure(err) {
		return g
	}
	g.viciDown = err.Error()
	if !cfg.Fallback {
		return g
	}
	g.source = sourceStatusall
	out, err := run(ctx, cfg.IpsecCommand, cfg.Timeout)
	if err != nil {
		g.err = asSourceError(err)
		return g
	}
	g.sas, err = parseStatusall(string(out))
	if err != nil {
		g.err = errProtocol
		return g
	}
	g.err = nil
	return g
}

func asSourceError(err error) error {
	var se *sourceError
	if errors.As(err, &se) {
		return se
	}
	return &sourceError{kind: "command_failed"}
}
