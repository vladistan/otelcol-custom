#!/usr/bin/env bash
# Tests check-go-tidy.sh against scratch modules with no dependency, so no network is used.
# Usage: test-check-go-tidy.sh
# Exit: 0 all pass, 1 a case failed.
set -euo pipefail
unset CDPATH

ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)"
readonly ROOT
readonly CHECK="$ROOT/scripts/check-go-tidy.sh"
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

# module DIR PATH : a module with no dependency at DIR/PATH.
module() {
  mkdir -p "$1/$2"
  local name="${2//\//-}"
  [ "$name" != "." ] || name="root"
  printf 'module example.com/%s\n\ngo 1.26.0\n' "$name" >"$1/$2/go.mod"
  printf 'package m\n' >"$1/$2/m.go"
}

tree="$SCRATCH/clean"
mkdir -p "$tree"
module "$tree" "."
module "$tree" "processor/a"
module "$tree" "test/b"
expect_exit_code "tidy modules pass" 0 "$CHECK" "$tree"
expect_output "the pass counts the modules" "3 modules are tidy"

tree="$SCRATCH/stale-sum"
mkdir -p "$tree"
module "$tree" "."
module "$tree" "processor/a"
printf 'example.com/gone v1.0.0 h1:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=\nexample.com/gone v1.0.0/go.mod h1:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=\n' >"$tree/processor/a/go.sum"
expect_exit_code "a go.sum with a module nothing needs fails" 1 "$CHECK" "$tree"
expect_output "the stale module is named by its directory" "processor/a is not tidy"
expect_output "the count of untidy modules is shown" "1 of 2 modules"

tree="$SCRATCH/build-output"
mkdir -p "$tree"
module "$tree" "."
module "$tree" "build/gateway"
printf 'example.com/gone v1.0.0 h1:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=\n' >"$tree/build/gateway/go.sum"
expect_exit_code "generated build output is not checked" 0 "$CHECK" "$tree"

expect_exit_code "a missing directory is a usage error" 2 "$CHECK" "$SCRATCH/absent"
expect_output "the missing directory is named" "is not a directory"
mkdir "$SCRATCH/no-go"
expect_exit_code "a directory without a go.mod is a usage error" 2 "$CHECK" "$SCRATCH/no-go"
expect_output "the missing module is named" "no go.mod"
expect_exit_code "an unknown option is a usage error" 2 "$CHECK" --bogus
expect_output "the unknown option is named" "unknown option --bogus"

[ "$failures" -eq 0 ]
