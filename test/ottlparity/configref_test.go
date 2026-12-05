// Copyright 2026 V-Lad
// SPDX-License-Identifier: Apache-2.0

package ottlparity

import (
	"strings"
	"testing"
)

type referenceConfig struct {
	On   bool `mapstructure:"on"`
	Rows []struct {
		Name string `mapstructure:"name"`
	} `mapstructure:"rows"`
}

const referenceDoc = "## Config\n\n| `on` | `false` | x |\n| `rows` | empty | x |\n| `rows[].name` | empty | x |\n"

func TestCheckConfigReference_ReportsEveryDifference(t *testing.T) {
	for name, c := range map[string]struct{ doc, want string }{
		"matching":      {referenceDoc, ""},
		"no section":    {"# x\n", "no \"## Config\""},
		"missing key":   {strings.Replace(referenceDoc, "| `rows[].name` | empty | x |\n", "", 1), `lacks "rows[].name"`},
		"unknown key":   {referenceDoc + "| `off` | empty | x |\n", `documents "off", which`},
		"wrong default": {strings.Replace(referenceDoc, "`false`", "`true`", 1), `"on" has default`},
		"repeated key":  {referenceDoc + "| `rows` | empty | x |\n", `"rows" twice`},
		"later section": {referenceDoc + "\n## Other\n\n| `off` | empty | x |\n", ""},
	} {
		t.Run(name, func(t *testing.T) {
			err := CheckConfigReference(c.doc, &referenceConfig{})

			if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
				t.Errorf("error = %v, want %q", err, c.want)
			}
		})
	}
}
