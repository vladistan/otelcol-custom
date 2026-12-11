// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package ipsecreceiver

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// stateChanging are command words that change strongSwan state, as vici
// command names or as ipsec subcommands.
var stateChanging = map[string]bool{
	"up": true, "down": true, "reload": true, "restart": true, "rekey": true, "terminate": true,
	"initiate": true, "stop": true, "start": true, "update": true, "route": true, "unroute": true,
	"load-conn": true, "unload-conn": true, "load-pool": true, "unload-pool": true,
	"load-shared": true, "unload-shared": true, "load-authority": true, "unload-authority": true,
	"load-cert": true, "load-key": true, "load-token": true, "flush-certs": true,
	"reload-settings": true, "redirect": true, "install": true, "uninstall": true,
	"reread": true, "rereadall": true, "purgeike": true, "purgecerts": true,
}

func stringArg(e ast.Expr) (string, bool) {
	lit, ok := e.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	s, err := strconv.Unquote(lit.Value)
	return s, err == nil
}

// TestSourcesUseOnlyReadOnlyStrongSwanCommands scans the non-test sources: no
// string literal names a state-changing command, the only vici requests are
// the list-sa registration and list-sas, and the only ipsec subcommand is
// statusall.
func TestSourcesUseOnlyReadOnlyStrongSwanCommands(t *testing.T) {
	files, err := filepath.Glob("*.go")
	require.NoError(t, err)
	fset := token.NewFileSet()
	var viciCalls, cmdCalls int
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, f, nil, 0)
		require.NoError(t, err, f)
		ast.Inspect(file, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.BasicLit:
				if s, ok := stringArg(x); ok {
					assert.False(t, stateChanging[strings.ToLower(s)], "%s uses the state-changing word %q", f, s)
				}
			case *ast.CallExpr:
				switch fn := x.Fun.(type) {
				case *ast.Ident:
					if fn.Name != "writePacket" || len(x.Args) != 3 {
						return true
					}
					viciCalls++
					if id, ok := x.Args[2].(*ast.Ident); ok {
						assert.Equal(t, "listSAEventName", id.Name, "%s: vici name constant", f)
					} else {
						s, _ := stringArg(x.Args[2])
						assert.Equal(t, "list-sas", s, "%s: vici command", f)
					}
				case *ast.SelectorExpr:
					if fn.Sel.Name != "CommandContext" {
						return true
					}
					cmdCalls++
					require.Len(t, x.Args, 3, "%s: command with exactly one argument", f)
					s, _ := stringArg(x.Args[2])
					assert.Equal(t, "statusall", s, "%s: ipsec subcommand", f)
				}
			}
			return true
		})
	}
	assert.Equal(t, 2, viciCalls, "the registration and list-sas")
	assert.Equal(t, 1, cmdCalls, "the one statusall run")
}
