#!/usr/bin/env bash
# Tests the stale *.go delete before each OCB call and check-ocb-clean.sh. No network.
# Usage: test-check-ocb-clean.sh
# Exit: 0 all pass, 1 a case failed.
set -euo pipefail
unset CDPATH

ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)"
readonly ROOT
readonly CHECK="$ROOT/scripts/check-ocb-clean.sh"
SCRATCH="$(mktemp -d)"
readonly SCRATCH
trap 'rm -rf "$SCRATCH"' EXIT

failures=0
pass() { echo "PASS: $1"; }
fail() {
  echo "FAIL: $1"
  failures=$((failures + 1))
}

# The delete lines of the recipes, with the just variables resolved.
subst() {
  sed -e 's/{{edge_windows_dir}}/build\/edge-windows/g' \
    -e 's/{{edge_darwin_dir}}/build\/edge-darwin/g' \
    -e 's/{{edge_freebsd_dir}}/build\/edge-freebsd/g' \
    -e 's/{{validate_freebsd_dir}}/build\/validate-freebsd/g'
}
grep -h -F -e "-maxdepth 1 -name '*.go' -delete" "$ROOT/justfile" "$ROOT"/just/*.just |
  sed 's/^ *//' | subst | sort -u >"$SCRATCH/deletes"

if [ "$(wc -l <"$SCRATCH/deletes")" -ge 8 ]; then
  pass "the recipes hold at least 8 distinct delete lines"
else
  fail "fewer than 8 delete lines"
fi

# Each delete line removes zz_stale.go, keeps go.mod and go.sum, and runs with no directory.
n=0
while IFS= read -r line; do
  n=$((n + 1))
  dir="$(sed -E 's/.*find ([^ ]+) .*/\1/' <<<"$line")"
  work="$SCRATCH/case$n"
  mkdir -p "$work/$dir"
  touch "$work/$dir/zz_stale.go" "$work/$dir/main.go" "$work/$dir/go.mod" "$work/$dir/go.sum" "$work/$dir/keep.txt"
  mkdir "$work/$dir/sub"
  touch "$work/$dir/sub/inner.go"
  if (cd "$work" && bash -euo pipefail -c "$line"); then
    if [ ! -e "$work/$dir/zz_stale.go" ] && [ ! -e "$work/$dir/main.go" ] &&
      [ -e "$work/$dir/go.mod" ] && [ -e "$work/$dir/go.sum" ] && [ -e "$work/$dir/keep.txt" ] &&
      [ -e "$work/$dir/sub/inner.go" ]; then
      pass "$dir: top-level *.go removed, go.mod, go.sum and nested files kept"
    else
      fail "$dir: wrong files left"
    fi
  else
    fail "$dir: the delete line failed with the directory present"
  fi
  empty="$SCRATCH/empty$n"
  mkdir "$empty"
  if (cd "$empty" && bash -euo pipefail -c "$line"); then
    pass "$dir: a missing directory is not an error"
  else
    fail "$dir: the delete line failed with no directory"
  fi
done <"$SCRATCH/deletes"

# The source check passes on the tree and fails when a delete is removed.
if "$CHECK" "$ROOT" >"$SCRATCH/out" 2>&1; then
  pass "check-ocb-clean passes on the tree"
else
  fail "check-ocb-clean fails on the tree"
  sed 's/^/    /' "$SCRATCH/out"
fi

copy="$SCRATCH/tree"
mkdir -p "$copy/just"
cp "$ROOT/justfile" "$copy/"
cp "$ROOT"/just/*.just "$copy/just/"
grep -v -F -e "find build/scrape -maxdepth 1" "$ROOT/justfile" >"$copy/justfile"
if "$CHECK" "$copy" >"$SCRATCH/out" 2>&1; then
  fail "check-ocb-clean passes with the scrape delete removed"
elif grep -q 'builder-scrape.yaml' "$SCRATCH/out"; then
  pass "check-ocb-clean names the recipe whose delete is missing"
else
  fail "check-ocb-clean failed without naming builder-scrape.yaml"
fi

sed "s|find build/edge-static -maxdepth 1 -name '\*.go' -delete|find build/edge -maxdepth 1 -name '*.go' -delete|" "$ROOT/justfile" >"$copy/justfile"
if "$CHECK" "$copy" >"$SCRATCH/out" 2>&1; then
  fail "check-ocb-clean passes with the wrong directory in a delete"
else
  pass "check-ocb-clean fails when a delete names the wrong directory"
fi

if [ "$failures" -ne 0 ]; then
  echo "$failures case(s) failed"
  exit 1
fi
echo "all passed"
