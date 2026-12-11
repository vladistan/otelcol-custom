#!/usr/bin/env bash
# Runs golangci-lint on the Go modules that own the given files, not on every module.
# A file maps to the nearest directory above it with a go.mod; none found means the root
# module (./processor/... ./receiver/...). Modules in lint-skip-modules.txt are dropped.
#
# Usage: lint-changed-modules.sh [FILE...]   (paths relative to the repo root or to the tool root)
# Env: LINT_CMD (default golangci-lint), LINT_DRY_RUN=1 prints "module<TAB>packages" per run,
#      LINT_SKIP_FILE names another skip list (tests; default scripts/lint-skip-modules.txt).
# Exit: 0 all runs passed or none planned, 1 a run failed.
set -euo pipefail
unset CDPATH

HERE="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)"
ROOT="${LINT_ROOT:-$(dirname -- "$HERE")}"
readonly HERE ROOT
readonly PREFIX="tools/otel-collector/"
readonly ROOT_PACKAGES="./processor/... ./receiver/..."

skipped() {
  grep -v '^[[:space:]]*#' "${LINT_SKIP_FILE:-$HERE/lint-skip-modules.txt}" | grep -qxF -- "$1"
}

# owner_module FILE : prints the module directory relative to ROOT, "." for the root module.
owner_module() {
  local dir
  dir="$(dirname -- "${1#"$PREFIX"}")"
  while [ "$dir" != "." ] && [ "$dir" != "/" ]; do
    if [ -f "$ROOT/$dir/go.mod" ]; then
      printf '%s\n' "$dir"
      return
    fi
    dir="$(dirname -- "$dir")"
  done
  printf '.\n'
}

modules=()
for f in "$@"; do
  case "$f" in *.go) ;; *) continue ;; esac
  modules+=("$(owner_module "$f")")
done

planned=()
if [ "${#modules[@]}" -gt 0 ]; then
  while IFS= read -r m; do
    if [ "$m" != "." ] && skipped "$m"; then
      continue
    fi
    planned+=("$m")
  done < <(printf '%s\n' "${modules[@]}" | sort -u)
fi

read -r -a cmd <<<"${LINT_CMD:-golangci-lint}"
status=0
for m in ${planned[@]+"${planned[@]}"}; do
  pkgs="./..."
  [ "$m" = "." ] && pkgs="$ROOT_PACKAGES"
  if [ -n "${LINT_DRY_RUN:-}" ]; then
    printf '%s\t%s\n' "$m" "$pkgs"
    continue
  fi
  echo "=== $m ==="
  # shellcheck disable=SC2086 # the package list is intentionally word-split
  (cd "$ROOT/$m" && "${cmd[@]}" run $pkgs) || status=1
done
exit "$status"
