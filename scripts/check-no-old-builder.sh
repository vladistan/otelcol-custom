#!/usr/bin/env bash
# Fails when the tree still carries the v0.115.0 default build: builder-config.yaml
# exists, a file outside the history files mentions 0.115.0, or the justfile does
# not hold exactly one OCB pin (a variable named ocb_version*) or still holds
# an otel_version variable.
# History files keep the string: CHANGELOG.md, PUB_MANIFEST.md, the plan directory,
# test/baselines/, go.sum and build/ output.
#
# Usage: check-no-old-builder.sh [DIR]   (default: the tool directory)
# Exit: 0 no old builder, 1 a problem found, 2 usage error or unreadable input.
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
[ -r "$dir/justfile" ] || die "cannot read $dir/justfile"

problems=()
if [ -e "$dir/builder-config.yaml" ]; then
  problems+=("builder-config.yaml still exists")
fi

hits="$(cd "$dir" && grep -rIn -E '0\.115\.0|v0\.115' . \
  --exclude-dir=build --exclude-dir=.git --exclude-dir=plans --exclude-dir=baselines \
  --exclude=CHANGELOG.md --exclude=PUB_MANIFEST.md --exclude=go.sum \
  --exclude=check-no-old-builder.sh --exclude=test-check-no-old-builder.sh || true)"
if [ -n "$hits" ]; then
  while IFS= read -r line; do
    problems+=("${line#./}")
  done <<<"$hits"
fi

pins="$(grep -c -E '^ocb[a-z0-9_]*[[:space:]]*:=' "$dir/justfile" || true)"
if [ "$pins" -ne 1 ]; then
  problems+=("justfile holds $pins OCB pins, not 1")
fi
if grep -q -E '^otel_version[[:space:]]*:=' "$dir/justfile"; then
  problems+=("justfile still sets otel_version")
fi

if [ "${#problems[@]}" -gt 0 ]; then
  printf '%s\n' "${problems[@]}"
  echo "${#problems[@]} problem(s) with the old builder"
  exit 1
fi
echo "no v0.115.0 use outside the history files, one OCB pin"
