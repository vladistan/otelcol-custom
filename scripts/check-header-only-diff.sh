#!/usr/bin/env bash
# Fails unless every change from BASE to HEAD is a Go license-header change.
# Usage: check-header-only-diff.sh [-C DIR] BASE [HEAD]
# Output: file: reason per violation. Exit: 0 clean, 1 violations, 2 error.
set -euo pipefail
unset CDPATH

readonly PROGRAM="${0##*/}"
ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)"
readonly ROOT
readonly HEADER_1="// Copyright The OpenTelemetry Authors"
readonly HEADER_2="// SPDX-License-Identifier: Apache-2.0"
# Preamble lines that may differ between the two versions of a file.
readonly DROPPABLE='^[[:space:]]*$|^// Copyright (The OpenTelemetry Authors|[0-9]{4} V-Lad)$|^// SPDX-License-Identifier: Apache-2\.0$|^[[:space:]]*//[[:space:]]*Modified by V-Lad'
readonly GENERATED='^// Code generated .* DO NOT EDIT\.$'

usage() {
  echo "usage: $PROGRAM [-C DIR] BASE [HEAD]" >&2
  exit 2
}

dir="$ROOT"
while getopts "C:" opt; do
  case "$opt" in
  C) dir="$OPTARG" ;;
  *) usage ;;
  esac
done
shift $((OPTIND - 1))
[ "$#" -ge 1 ] && [ "$#" -le 2 ] || usage
base="$1"
head="${2:-HEAD}"

git_in() { git -C "$dir" "$@"; }
for rev in "$base" "$head"; do
  git_in rev-parse --verify --quiet "$rev^{commit}" >/dev/null || {
    echo "$PROGRAM: unknown revision $rev" >&2
    exit 2
  }
done

# preamble FILE: the lines before the package clause.
preamble() { awk '/^package /{exit} {print}' "$1"; }
# body FILE: the package clause and everything after it.
body() { awk '/^package /{found=1} found' "$1"; }

SCRATCH="$(mktemp -d)"
readonly SCRATCH
trap 'rm -rf "$SCRATCH"' EXIT

violations=0
checked=0
fail() {
  echo "$1: $2"
  violations=$((violations + 1))
}

# check_go FILE: compares the base and head versions of one modified Go file.
check_go() {
  local f="$1" old="$SCRATCH/old" new="$SCRATCH/new"
  case "/$f/" in */testdata/*) fail "$f" "testdata file changed" ;; esac
  git_in show "$base:./$f" >"$old" 2>/dev/null || {
    fail "$f" "file is new"
    return
  }
  git_in show "$head:./$f" >"$new" 2>/dev/null || {
    fail "$f" "file is deleted"
    return
  }
  [ "$(sed -n 1p "$new")" = "$HEADER_1" ] && [ "$(sed -n 2p "$new")" = "$HEADER_2" ] &&
    [ -z "$(sed -n 3p "$new")" ] || fail "$f" "does not start with the header and a blank line"
  [ "$(preamble "$new" | grep -cE '^// (Copyright|SPDX-License-Identifier)')" -eq 2 ] ||
    fail "$f" "header lines are missing or repeated before the package clause"
  if grep -qE "$GENERATED" < <(preamble "$new"); then
    fail "$f" "generated file changed"
  fi
  cmp -s <(body "$old") <(body "$new") || fail "$f" "code after the package clause changed"
  cmp -s <(preamble "$old" | grep -vE "$DROPPABLE") <(preamble "$new" | grep -vE "$DROPPABLE") ||
    fail "$f" "lines before the package clause changed beyond the header"
}

git_in diff --name-only --no-renames --relative -z "$base" "$head" -- . >"$SCRATCH/changed" || {
  echo "$PROGRAM: git diff failed" >&2
  exit 2
}
while IFS= read -r -d '' f; do
  checked=$((checked + 1))
  case "$f" in
  *.go) check_go "$f" ;;
  *) fail "$f" "not a Go file" ;;
  esac
done <"$SCRATCH/changed"

if [ "$violations" -gt 0 ]; then
  echo "$PROGRAM: $violations violations in $checked changed files" >&2
  exit 1
fi
echo "$PROGRAM: $checked changed files, header changes only"
