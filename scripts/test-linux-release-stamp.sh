#!/usr/bin/env bash
# Checks that the Linux build recipes stamp the release and that the nested static
# build of build-edge-linux gets the version of the outer run. Reads the output of
# `just --dry-run`; builds nothing, starts no container, no network.
# Usage: test-linux-release-stamp.sh
# Exit: 0 all pass, 1 a case failed.
set -euo pipefail
unset CDPATH

ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)"
readonly ROOT
cd "$ROOT"
VERSION_NOW="$(tr -d '\n' <VERSION)"
readonly VERSION_NOW
readonly OVERRIDE="9.9.9"
SCRATCH="$(mktemp -d)"
readonly SCRATCH
trap 'rm -rf "$SCRATCH"' EXIT

failures=0
pass() { echo "PASS: $1"; }
fail() {
  echo "FAIL: $1"
  failures=$((failures + 1))
}

# expect_grep NAME PATTERN FILE
expect_grep() {
  if grep -Eq -- "$2" "$3"; then pass "$1"; else fail "$1 (no match for $2 in ${3##*/})"; fi
}

# joined FILE: the file with backslash line continuations folded into one line.
joined() { awk '{ if (sub(/\\$/, "")) { printf "%s", $0 } else { print } }' "$1"; }

# The four Linux recipes pass the release stamp tag the stamp check reads.
for recipe in build-edge-linux build-edge-static-linux build-gateway-linux build-scrape-linux; do
  out="$SCRATCH/$recipe"
  just --dry-run version="$OVERRIDE" "$recipe" >"$out" 2>&1 || true
  if joined "$out" | grep -E 'go build' | grep -Eq -- "-tags[ =]\"?([^\" ]*,)?release_$OVERRIDE(,[^\" ]*)?\"?( |$)"; then
    pass "$recipe builds with the tag release_$OVERRIDE"
  else
    fail "$recipe does not pass the tag release_$OVERRIDE to go build"
  fi
done

# build-edge-linux builds the static edge in a nested just run, which must get the outer version.
nested="$SCRATCH/nested"
just --dry-run version="$OVERRIDE" build-edge-linux >"$nested" 2>&1 || true
if grep -E 'just .*build-edge-static-linux' "$nested" | grep -Eq -- "version=$OVERRIDE( |$)"; then
  pass "the nested static build gets version=$OVERRIDE"
else
  fail "the nested static build does not get version=$OVERRIDE"
fi
if grep -E 'just .*build-edge-static-linux' "$nested" | grep -Fq -- "$VERSION_NOW"; then
  fail "the nested static build line carries the VERSION file value $VERSION_NOW"
else
  pass "the nested static build line does not carry the VERSION file value"
fi

# stage-public-artifacts checks the stamp of each staged Linux binary with the run's version
# before it copies anything.
stage="$SCRATCH/stage"
just --dry-run version="$OVERRIDE" stage-public-artifacts >"$stage" 2>&1 || true
for bin in build/edge-static/otelcol-edge build/edge/otelcol-edge build/gateway/otelcol-gateway; do
  if grep -Eq -- "scripts/check-release-stamp\\.sh \"?$bin\"? \"?$OVERRIDE\"?( |\$)" "$stage"; then
    pass "staging checks the release stamp of $bin for $OVERRIDE"
  else
    fail "staging does not check the release stamp of $bin for $OVERRIDE"
  fi
done
if grep -F 'check-release-stamp.sh' "$stage" | grep -Fq -- "$VERSION_NOW"; then
  fail "a staging stamp check carries the VERSION file value $VERSION_NOW"
else
  pass "no staging stamp check carries the VERSION file value"
fi
# Every stamp check comes before the first copy into the staging directory.
first_cp="$(grep -n 'cp build/' "$stage" | head -n1 | cut -d: -f1)"
last_stamp="$(grep -n 'check-release-stamp.sh' "$stage" | tail -n1 | cut -d: -f1)"
if [ -n "$last_stamp" ] && [ -n "$first_cp" ] && [ "$last_stamp" -lt "$first_cp" ]; then
  pass "the stamp checks run before the first copy"
else
  fail "the stamp checks do not all run before the first copy"
fi

[ "$failures" -eq 0 ]
