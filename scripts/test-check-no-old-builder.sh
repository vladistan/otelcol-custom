#!/usr/bin/env bash
# Tests check-no-old-builder.sh against scratch trees. No network.
# Usage: test-check-no-old-builder.sh
# Exit: 0 all pass, 1 a case failed.
set -euo pipefail
unset CDPATH

ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)"
readonly ROOT
readonly CHECK="$ROOT/scripts/check-no-old-builder.sh"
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

# new_tree NAME : a clean tree with one OCB pin in the justfile.
new_tree() {
  local dir="$SCRATCH/$1"
  mkdir -p "$dir/plans" "$dir/test/baselines/gomod" "$dir/build" "$dir/scripts"
  printf 'ocb_version := "0.166.0"\n\ngenerate-edge:\n    go run builder@v{{ocb_version}}\n' >"$dir/justfile"
  printf 'OCB v0.166.0\n' >"$dir/README.md"
  printf 'module x\n\ngo 1.26.0\n' >"$dir/go.mod"
  echo "$dir"
}

dir="$(new_tree clean)"
expect_exit_code "a clean tree passes" 0 "$CHECK" "$dir"
expect_output "the pass says what it checked" "no v0.115.0 use"

dir="$(new_tree history)"
printf 'The base was 0.115.0 before.\n' >"$dir/CHANGELOG.md"
printf 'v0.115.0 removed.\n' >"$dir/plans"/08.md
printf 'go.opentelemetry.io/collector v0.115.0\n' >"$dir/test/baselines/gomod/old.txt"
printf 'x v0.115.0 h1:abc\n' >"$dir/go.sum"
printf 'old 0.115.0\n' >"$dir/build/stale.txt"
printf 'old 0.115.0\n' >"$dir/PUB_MANIFEST.md"
expect_exit_code "history files and build output may keep the string" 0 "$CHECK" "$dir"

dir="$(new_tree builder)"
printf 'dist:\n  name: default\n' >"$dir/builder-config.yaml"
expect_exit_code "builder-config.yaml present fails" 1 "$CHECK" "$dir"
expect_output "the file is named" "builder-config.yaml still exists"

dir="$(new_tree readme)"
printf 'go install builder@v0.115.0\n' >"$dir/README.md"
expect_exit_code "a v0.115.0 use in the README fails" 1 "$CHECK" "$dir"
expect_output "the file and line are named" "README.md:1"

dir="$(new_tree gomod)"
printf 'module x\n\nrequire go.opentelemetry.io/collector/component v0.115.0\n' >"$dir/go.mod"
expect_exit_code "a v0.115.0 pin in a go.mod fails" 1 "$CHECK" "$dir"
expect_output "the go.mod is named" "go.mod:3"

dir="$(new_tree script)"
printf '# builds with 0.115.0\n' >"$dir/scripts/x.sh"
expect_exit_code "a use in a script fails" 1 "$CHECK" "$dir"
expect_output "the script is named" "scripts/x.sh:1"

dir="$(new_tree twopins)"
printf 'ocb_version := "0.166.0"\nocb_version_v164 := "0.166.0"\n' >"$dir/justfile"
expect_exit_code "two OCB pins in the justfile fail" 1 "$CHECK" "$dir"
expect_output "the pin count is named" "2 OCB pins"

dir="$(new_tree nopin)"
printf 'generate:\n    true\n' >"$dir/justfile"
expect_exit_code "no OCB pin in the justfile fails" 1 "$CHECK" "$dir"
expect_output "the missing pin is named" "0 OCB pins"

dir="$(new_tree otelver)"
printf 'ocb_version := "0.166.0"\notel_version := "0.166.0"\n' >"$dir/justfile"
expect_exit_code "an otel_version variable fails" 1 "$CHECK" "$dir"
expect_output "the variable is named" "otel_version"

dir="$(new_tree two)"
printf 'old 0.115.0\n' >"$dir/README.md"
printf 'old 0.115.0\n' >"$dir/builder-config.yaml"
expect_exit_code "two problems are both reported" 1 "$CHECK" "$dir"
expect_output "the count covers the file and both uses" "3 problem"

expect_exit_code "a missing directory is a usage error" 2 "$CHECK" "$SCRATCH/nope"
expect_output "the missing directory is named" "is not a directory"
mkdir "$SCRATCH/nojust"
expect_exit_code "a directory without a justfile is an error" 2 "$CHECK" "$SCRATCH/nojust"
expect_output "the missing justfile is named" "cannot read"
expect_exit_code "an unknown option is a usage error" 2 "$CHECK" --bogus
expect_output "the unknown option is named" "unknown option --bogus"

# The real tree.
expect_exit_code "the repository has no v0.115.0 use outside the history files" 0 "$CHECK"

[ "$failures" -eq 0 ]
