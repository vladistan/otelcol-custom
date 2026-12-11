#!/usr/bin/env bash
# Prints what the lint sweep runs on, one tab-separated line per Go module or listed directory:
#   MODULE<TAB>PACKAGES<TAB>lint
#   PATH<TAB>-<TAB>skip<TAB>REASON
# Every Go module of the tree is planned (the root module lints ./processor/... ./receiver/...),
# unless scripts/lint-skip-modules.txt lists it. Every Go directory of the root module outside
# ./processor and ./receiver (the main of the manifests) must be listed there too.
# A skip entry is a path with a line "# reason: TEXT" directly above it.
# Fails when an entry has no reason, is listed twice or names nothing, or when a Go directory
# is neither linted nor listed.
#
# Usage: lint-modules.sh [DIR]   (default: the tool directory)
# Exit: 0 fully covered, 1 a problem found, 2 usage error or unreadable input.
set -euo pipefail
unset CDPATH

readonly PROGRAM="${0##*/}"

die() {
  echo "$PROGRAM: $*" >&2
  exit 2
}

[ $# -le 1 ] || die "usage: $PROGRAM [DIR]"
case "${1:-}" in
-*) die "unknown option $1" ;;
esac
if [ $# -eq 1 ]; then
  dir="$1"
else
  dir="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)" || die "cannot resolve the script directory"
fi
[ -d "$dir" ] || die "$dir is not a directory"
[ -f "$dir/go.mod" ] || die "$dir has no go.mod"
readonly SKIP_FILE="$dir/scripts/lint-skip-modules.txt"

# Module directories relative to DIR, "." first, without generated build output.
modules=(".")
while IFS= read -r gomod; do
  rel="${gomod#"$dir"/}"
  rel="${rel%/go.mod}"
  [ "$rel" != "go.mod" ] || continue
  modules+=("$rel")
done < <(find "$dir" -name go.mod -not -path '*/build/*' | LC_ALL=C sort)

is_module() {
  local m
  for m in "${modules[@]}"; do
    [ "$m" != "$1" ] || return 0
  done
  return 1
}

# Go directories owned by the root module (no go.mod between them and DIR).
root_go_dirs=()
while IFS= read -r d; do
  rel="${d#"$dir"/}"
  p="$rel"
  owned=true
  while [ "$p" != "." ]; do
    if [ -f "$dir/$p/go.mod" ]; then
      owned=false
      break
    fi
    p="$(dirname -- "$p")"
  done
  [ "$owned" = true ] && root_go_dirs+=("$rel")
done < <(find "$dir" -name '*.go' -not -path '*/build/*' -exec dirname {} \; | LC_ALL=C sort -u)

problems=()
skip_paths=()
skip_reasons=()
reason=""
if [ -f "$SKIP_FILE" ]; then
  while IFS= read -r line || [ -n "$line" ]; do
    case "$line" in
    "# reason: "*)
      reason="${line#\# reason: }"
      continue
      ;;
    "#"* | "")
      [ -z "$line" ] && reason=""
      continue
      ;;
    esac
    path="${line%%[[:space:]]*}"
    if [ -z "$reason" ]; then
      problems+=("$path has no \"# reason: \" line above it")
    fi
    for seen in ${skip_paths[@]+"${skip_paths[@]}"}; do
      if [ "$seen" = "$path" ]; then
        problems+=("$path is listed twice")
      fi
    done
    if ! is_module "$path" && ! find "$dir/$path" -maxdepth 1 -name '*.go' 2>/dev/null | grep -q .; then
      problems+=("$path is not a Go module or a Go directory of the tree")
    fi
    skip_paths+=("$path")
    skip_reasons+=("$reason")
    reason=""
  done <"$SKIP_FILE"
fi

skipped_index() {
  local i
  for i in "${!skip_paths[@]}"; do
    if [ "${skip_paths[i]}" = "$1" ]; then
      echo "$i"
      return 0
    fi
  done
  return 1
}

# Root-module Go directories outside ./processor and ./receiver need a lint run or a listing.
for d in ${root_go_dirs[@]+"${root_go_dirs[@]}"}; do
  case "$d" in
  processor | processor/* | receiver | receiver/*) continue ;;
  esac
  skipped_index "$d" >/dev/null || problems+=("$d has Go files that no lint run covers")
done

if [ "${#problems[@]}" -gt 0 ]; then
  printf '%s\n' "${problems[@]}"
  echo "${#problems[@]} problem(s) in the lint coverage"
  exit 1
fi

for m in "${modules[@]}"; do
  if idx="$(skipped_index "$m")"; then
    printf '%s\t-\tskip\t%s\n' "$m" "${skip_reasons[idx]}"
  elif [ "$m" = "." ]; then
    printf '.\t./processor/... ./receiver/...\tlint\n'
  else
    printf '%s\t./...\tlint\n' "$m"
  fi
done
for i in "${!skip_paths[@]}"; do
  is_module "${skip_paths[i]}" || printf '%s\t-\tskip\t%s\n' "${skip_paths[i]}" "${skip_reasons[i]}"
done
