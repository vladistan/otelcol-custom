#!/usr/bin/env bash
# Tests lint-modules.sh against scratch trees. No network.
# Usage: test-lint-modules.sh
# Exit: 0 all pass, 1 a case failed.
set -euo pipefail
unset CDPATH

ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)"
readonly ROOT
readonly LIST="$ROOT/scripts/lint-modules.sh"
SCRATCH="$(mktemp -d)"
readonly SCRATCH
trap 'rm -rf "$SCRATCH"' EXIT

failures=0

# expect_exit_code NAME WANT_CODE CMD... : runs CMD, compares its exit code.
# The command output stays in $SCRATCH/out for expect_output.
expect_exit_code() {
  local name="$1" want="$2" got=0
  shift 2
  "$@" >"$SCRATCH/out" 2>&1 || got=$?
  if [ "$got" -eq "$want" ]; then
    echo "PASS: $name"
  else
    echo "FAIL: $name (want exit code $want, got $got)"
    sed 's/^/    /' "$SCRATCH/out"
    failures=$((failures + 1))
  fi
}

# expect_output NAME PATTERN : the last command output contains PATTERN.
expect_output() {
  if grep -q -- "$2" "$SCRATCH/out"; then
    echo "PASS: $1"
  else
    echo "FAIL: $1 (no match for $2)"
    sed 's/^/    /' "$SCRATCH/out"
    failures=$((failures + 1))
  fi
}

# expect_no_output NAME PATTERN : the last command output does not contain PATTERN.
expect_no_output() {
  if grep -q -- "$2" "$SCRATCH/out"; then
    echo "FAIL: $1 (found $2)"
    sed 's/^/    /' "$SCRATCH/out"
    failures=$((failures + 1))
  else
    echo "PASS: $1"
  fi
}

# new_tree NAME : a root module with a stub package, two nested modules and a skip list.
new_tree() {
  local dir="$SCRATCH/$1"
  mkdir -p "$dir/scripts" "$dir/processor/stub" "$dir/processor/a" "$dir/receiver/b" "$dir/build/gateway"
  printf 'module example.com/root\n\ngo 1.26.0\n' >"$dir/go.mod"
  printf 'package stub\n' >"$dir/processor/stub/stub.go"
  printf 'module example.com/a\n\ngo 1.26.0\n' >"$dir/processor/a/go.mod"
  printf 'package a\n' >"$dir/processor/a/a.go"
  printf 'module example.com/b\n\ngo 1.26.0\n' >"$dir/receiver/b/go.mod"
  printf 'package b\n' >"$dir/receiver/b/b.go"
  printf 'module example.com/generated\n' >"$dir/build/gateway/go.mod"
  printf '# Modules that golangci-lint skips.\n# Each path has a "# reason:" line above it.\n' >"$dir/scripts/lint-skip-modules.txt"
  echo "$dir"
}

dir="$(new_tree plain)"
expect_exit_code "a tree with no skip entry plans every module" 0 "$LIST" "$dir"
expect_output "the root module lints the processor and receiver packages" "^\.	./processor/... ./receiver/...	lint"
expect_output "a nested module lints all its packages" "^processor/a	./...	lint"
expect_output "another nested module is planned" "^receiver/b	./...	lint"
expect_no_output "generated build output is not a module of the tree" "build/gateway"

dir="$(new_tree skipped)"
printf '# reason: stale go.sum until the next tidy\nprocessor/a\n' >>"$dir/scripts/lint-skip-modules.txt"
expect_exit_code "a skipped module with a reason is accepted" 0 "$LIST" "$dir"
expect_output "the skipped module shows its reason" "^processor/a	-	skip	stale go.sum until the next tidy"
expect_output "the other module is still linted" "^receiver/b	./...	lint"

dir="$(new_tree no-reason)"
printf 'processor/a\n' >>"$dir/scripts/lint-skip-modules.txt"
expect_exit_code "a skip entry without a reason fails" 1 "$LIST" "$dir"
expect_output "the entry without a reason is named" "processor/a has no .# reason: . line above it"

dir="$(new_tree stale-entry)"
printf '# reason: gone\nprocessor/removed\n' >>"$dir/scripts/lint-skip-modules.txt"
expect_exit_code "a skip entry that names no module fails" 1 "$LIST" "$dir"
expect_output "the stale entry is named" "processor/removed is not a Go module or a Go directory of the tree"

dir="$(new_tree duplicate)"
printf '# reason: one\nprocessor/a\n# reason: two\nprocessor/a\n' >>"$dir/scripts/lint-skip-modules.txt"
expect_exit_code "a duplicate skip entry fails" 1 "$LIST" "$dir"
expect_output "the duplicate is named" "processor/a is listed twice"

# Go directories of the root module outside ./processor and ./receiver.
dir="$(new_tree cmd-unlisted)"
mkdir -p "$dir/cmd/main"
printf 'package main\n' >"$dir/cmd/main/main.go"
expect_exit_code "a root-module Go directory that is neither linted nor listed fails" 1 "$LIST" "$dir"
expect_output "the uncovered directory is named" "cmd/main has Go files that no lint run covers"

dir="$(new_tree cmd-listed)"
mkdir -p "$dir/cmd/main"
printf 'package main\n' >"$dir/cmd/main/main.go"
printf '# reason: builds only inside a generated module; linted there\ncmd/main\n' >>"$dir/scripts/lint-skip-modules.txt"
expect_exit_code "a root-module Go directory listed with a reason passes" 0 "$LIST" "$dir"
expect_output "the listed directory shows its reason" "^cmd/main	-	skip	builds only inside a generated module"

dir="$(new_tree own-module-dir)"
mkdir -p "$dir/shape/x"
printf 'module example.com/x\n\ngo 1.26.0\n' >"$dir/shape/x/go.mod"
printf 'package x\n' >"$dir/shape/x/x.go"
expect_exit_code "a module outside processor, receiver and stanza is planned" 0 "$LIST" "$dir"
expect_output "the module of another top directory is linted" "^shape/x	./...	lint"

dir="$(new_tree nested-dir-in-module)"
mkdir -p "$dir/processor/a/internal/deep"
printf 'package deep\n' >"$dir/processor/a/internal/deep/d.go"
expect_exit_code "a Go directory inside a nested module is covered by that module" 0 "$LIST" "$dir"

expect_exit_code "a missing directory is a usage error" 2 "$LIST" "$SCRATCH/absent"
expect_output "the missing directory is named" "is not a directory"
mkdir "$SCRATCH/no-go"
expect_exit_code "a directory without go.mod is a usage error" 2 "$LIST" "$SCRATCH/no-go"
expect_output "the missing root go.mod is named" "no go.mod"
expect_exit_code "an unknown option is a usage error" 2 "$LIST" --bogus
expect_output "the unknown option is named" "unknown option --bogus"

# The real tree: every module and every root-module Go directory is linted or listed with a reason.
expect_exit_code "the repository tree is fully covered" 0 "$LIST"
expect_output "cmd/otelcol-custom is listed with a reason" "^cmd/otelcol-custom	-	skip	"

[ "$failures" -eq 0 ]
