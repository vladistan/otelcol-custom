// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package lookup

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

type row struct {
	Key  string `yaml:"key"`
	Name string `yaml:"name"`
}

func rowKey(r row) string { return r.Key }

func write(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "table.yaml")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLoad_DuplicateKey_FailsAndNamesTheRow(t *testing.T) {
	p := write(t, "- {key: a, name: one}\n- {key: b, name: two}\n- {key: a, name: three}\n")

	_, err := Load(p, rowKey, false)

	if err == nil || !strings.Contains(err.Error(), "row 3") || !strings.Contains(err.Error(), `"a"`) {
		t.Fatalf("err = %v, want it to name row 3 and the key", err)
	}
}

func TestLoad_EmptyKey_FailsAndNamesTheRow(t *testing.T) {
	p := write(t, "- {key: a, name: one}\n- {key: '', name: two}\n")

	_, err := Load(p, rowKey, false)

	if err == nil || !strings.Contains(err.Error(), "row 2") {
		t.Fatalf("err = %v, want it to name row 2", err)
	}
}

func TestLoad_MissingFile_FailsAndNamesThePath(t *testing.T) {
	p := filepath.Join(t.TempDir(), "absent.yaml")

	_, err := Load(p, rowKey, false)

	if err == nil || !strings.Contains(err.Error(), p) {
		t.Fatalf("err = %v, want it to name %s", err, p)
	}
}

func TestLoad_EmptyFile_IsAValidEmptyTable(t *testing.T) {
	for name, body := range map[string]string{"empty": "", "comment only": "# nothing yet\n", "empty list": "[]\n"} {
		tab, err := Load(write(t, body), rowKey, false)

		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if _, ok := tab.Get("a"); ok || tab.Len() != 0 {
			t.Fatalf("%s: an empty table found a row or has a length", name)
		}
	}
}

func TestGet_IsExactAndCaseSensitive(t *testing.T) {
	tab, err := Load(write(t, "- {key: host-a, name: one}\n- {key: Host-A, name: two}\n"), rowKey, false)
	if err != nil {
		t.Fatal(err)
	}

	if r, ok := tab.Get("Host-A"); !ok || r.Name != "two" {
		t.Fatalf("Host-A = %v %v", r, ok)
	}
	if r, ok := tab.Get("host-a"); !ok || r.Name != "one" {
		t.Fatalf("host-a = %v %v", r, ok)
	}
	if _, ok := tab.Get("HOST-A"); ok {
		t.Fatal("HOST-A matched a row of another case")
	}
	if _, ok := tab.Get("host-"); ok {
		t.Fatal("a prefix matched in exact mode")
	}
}

func TestGet_GlobTable_FirstMatchingRowWins(t *testing.T) {
	tab, err := Load(write(t, "- {key: 'pve*', name: wide}\n- {key: 'pve1?', name: narrow}\n- {key: 'nas-?', name: nas}\n"), rowKey, true)
	if err != nil {
		t.Fatal(err)
	}

	if r, ok := tab.Get("pve1x"); !ok || r.Name != "wide" {
		t.Fatalf("pve1x = %v %v, want the first matching row", r, ok)
	}
	if r, ok := tab.Get("nas-1"); !ok || r.Name != "nas" {
		t.Fatalf("nas-1 = %v %v", r, ok)
	}
	if _, ok := tab.Get("NAS-1"); ok {
		t.Fatal("a glob matched another case")
	}
	if _, ok := tab.Get("other"); ok {
		t.Fatal("an unmatched name found a row")
	}
}

func TestLoad_BadGlob_FailsAndNamesTheRow(t *testing.T) {
	_, err := Load(write(t, "- {key: a, name: one}\n- {key: 'pve[', name: two}\n"), rowKey, true)

	if err == nil || !strings.Contains(err.Error(), "row 2") {
		t.Fatalf("err = %v, want it to name row 2", err)
	}
}

func TestLoad_NotAList_Fails(t *testing.T) {
	if _, err := Load(write(t, "key: a\nname: one\n"), rowKey, false); err == nil {
		t.Fatal("a mapping was read as a table")
	}
}

func TestSource_HasNoCommandAndNoNetworkImport(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), f, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range parsed.Imports {
			path, _ := strconv.Unquote(imp.Path.Value)
			if path == "os/exec" || path == "net" || strings.HasPrefix(path, "net/") || path == "syscall" {
				t.Errorf("%s imports %s", f, path)
			}
		}
	}
}

func TestLoad_UnknownKey_FailsAndNamesTheFileTheRowAndTheKey(t *testing.T) {
	p := write(t, "- {key: a, name: one}\n- {key: b, extra: two}\n")

	_, err := Load(p, rowKey, false)

	if err == nil {
		t.Fatal("Load accepted a row with an unknown key")
	}
	for _, want := range []string{p, "row 2", `"extra"`} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want it to hold %q", err, want)
		}
	}
}

func TestLoad_UnknownKeyInTheFirstRow_NamesRowOne(t *testing.T) {
	p := write(t, "- key: a\n  colour: red\n")

	_, err := Load(p, rowKey, false)

	if err == nil || !strings.Contains(err.Error(), "row 1") || !strings.Contains(err.Error(), `"colour"`) {
		t.Fatalf("err = %v, want row 1 and the key", err)
	}
}

func TestLoad_EmptyFileEmptyListAndComments_LoadAsEmptyTables(t *testing.T) {
	for name, body := range map[string]string{
		"empty file":      "",
		"empty list":      "[]\n",
		"empty list flow": "[ ]",
		"only comments":   "# nothing here\n",
		"document marker": "---\n",
		"null":            "~\n",
	} {
		tab, err := Load(write(t, body), rowKey, false)

		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if tab.Len() != 0 {
			t.Errorf("%s: %d rows, want none", name, tab.Len())
		}
		if _, ok := tab.Get("a"); ok {
			t.Errorf("%s: an empty table matched a name", name)
		}
	}
}

func TestLoad_ARowThatIsNotAMapping_FailsAndNamesTheRow(t *testing.T) {
	p := write(t, "- {key: a}\n- just text\n")

	_, err := Load(p, rowKey, false)

	if err == nil || !strings.Contains(err.Error(), "row 2") {
		t.Fatalf("err = %v, want it to name row 2", err)
	}
}

func TestLoad_AFileThatIsNotAList_StillFails(t *testing.T) {
	_, err := Load(write(t, "key: a\n"), rowKey, false)

	if err == nil || !strings.Contains(err.Error(), "list") {
		t.Fatalf("err = %v, want a list error", err)
	}
}
