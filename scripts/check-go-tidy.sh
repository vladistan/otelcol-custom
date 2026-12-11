#!/usr/bin/env bash
# Fails when `go mod tidy` would change the go.mod or go.sum of any Go module of the tree, which
# catches go.sum entries for modules that nothing needs any more. Skips generated build output.
#
# Usage: check-go-tidy.sh [DIR]   (default: the tool directory)
# Exit: 0 every module is tidy, 1 a module is not tidy, 2 usage error or unreadable input.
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

modules=()
while IFS= read -r gomod; do
  rel="$(dirname -- "${gomod#"$dir"/}")"
  modules+=("$rel")
done < <(find "$dir" -name go.mod -not -path '*/build/*' | LC_ALL=C sort)

untidy=()
for m in "${modules[@]}"; do
  if ! (cd "$dir/$m" && go mod tidy -diff >/dev/null 2>&1); then
    untidy+=("$m")
  fi
done

if [ "${#untidy[@]}" -gt 0 ]; then
  for m in "${untidy[@]}"; do
    echo "$m is not tidy: run go mod tidy there"
  done
  echo "${#untidy[@]} of ${#modules[@]} modules are not tidy"
  exit 1
fi
echo "${#modules[@]} modules are tidy"
