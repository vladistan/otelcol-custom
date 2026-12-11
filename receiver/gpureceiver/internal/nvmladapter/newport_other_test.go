// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

//go:build !(linux && cgo) && !windows

package nvmladapter

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestNewPortReportsPlatformUnsupported(t *testing.T) {
	p, err := NewPort("")

	assert.Nil(t, p)
	assert.ErrorIs(t, err, ErrPlatformUnsupported)
}
