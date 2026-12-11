// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package ottlparity

import (
	"errors"
	"strings"
)

const migrationHeading = "## Migration from OTTL"

// MigrationSnippet returns the first fenced block under the heading "## Migration from OTTL" of a
// component's doc. A replacing component's tests call it, so a doc without the block fails the build.
func MigrationSnippet(doc string) (string, error) {
	_, rest, ok := strings.Cut(doc, migrationHeading+"\n")
	if !ok {
		return "", errors.New(`the doc has no "` + migrationHeading + `" heading`)
	}
	if next := strings.Index(rest, "\n## "); next >= 0 {
		rest = rest[:next]
	}
	_, after, ok := strings.Cut(rest, "```")
	if !ok {
		return "", errors.New("the migration section has no fenced block")
	}
	_, body, _ := strings.Cut(after, "\n")
	block, _, ok := strings.Cut(body, "```")
	if !ok || strings.TrimSpace(block) == "" {
		return "", errors.New("the migration block is empty or not closed")
	}
	return block, nil
}
