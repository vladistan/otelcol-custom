#!/usr/bin/env bash
# Tests lint-changed-modules.sh against a scratch module tree and a counting stub.
# Usage: test-lint-changed-modules.sh
# Exit: 0 all pass, 1 a case failed.
set -euo pipefail
unset CDPATH

HERE="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)"
readonly HERE
readonly LINT="$HERE/lint-changed-modules.sh"
SCRATCH="$(mktemp -d)"
readonly SCRATCH
trap 'rm -rf "$SCRATCH"' EXIT

failures=0
readonly TREE="$SCRATCH/tree"
for m in receiver/alpha processor/beta processor/logrecombineprocessor; do
  mkdir -p "$TREE/$m/internal/deep"
  : >"$TREE/$m/go.mod"
  : >"$TREE/$m/internal/deep/x.go"
  : >"$TREE/$m/x.go"
done
mkdir -p "$TREE/processor/rootstub" "$TREE/cmd"
# The skip list of these cases is a scratch file, so they do not depend on the entries of the real one.
printf '# reason: a module that stays off the lint run\nprocessor/logrecombineprocessor\n' >"$SCRATCH/skip-list.txt"
export LINT_SKIP_FILE="$SCRATCH/skip-list.txt"
: >"$TREE/go.mod"
: >"$TREE/processor/rootstub/x.go"

cat >"$SCRATCH/stub" <<'STUB'
#!/usr/bin/env bash
# Records the working directory and arguments; fails when STUB_FAIL_IN matches the directory.
echo "$PWD $*" >>"$STUB_LOG"
case "$PWD" in *"${STUB_FAIL_IN:-@none@}") exit 1 ;; esac
exit 0
STUB
chmod +x "$SCRATCH/stub"

# plan NAME WANT_LINES ARGS... : dry run; compares the number of planned runs.
plan() {
  local name="$1" want="$2" got
  shift 2
  LINT_ROOT="$TREE" LINT_DRY_RUN=1 "$LINT" "$@" >"$SCRATCH/out" 2>&1 || true
  got="$(grep -c . "$SCRATCH/out" || true)"
  if [ "$got" -eq "$want" ]; then
    echo "PASS: $name"
  else
    echo "FAIL: $name (want $want runs, got $got)"
    sed 's/^/    /' "$SCRATCH/out"
    failures=$((failures + 1))
  fi
}

has_line() {
  if grep -qxF -- "$2" "$SCRATCH/out"; then
    echo "PASS: $1"
  else
    echo "FAIL: $1 (no line $2)"
    sed 's/^/    /' "$SCRATCH/out"
    failures=$((failures + 1))
  fi
}

tab=$'\t'
plan "a file in a nested module gives one run" 1 receiver/alpha/x.go
has_line "the nested run lints ./..." "receiver/alpha${tab}./..."
plan "a deep file maps to its module" 1 receiver/alpha/internal/deep/x.go
has_line "the deep file maps to the module root" "receiver/alpha${tab}./..."
plan "a file in the root module gives one run" 1 processor/rootstub/x.go
has_line "the root run keeps the old packages" ".${tab}./processor/... ./receiver/..."
plan "a file outside processor and receiver maps to the root" 1 cmd/main.go
plan "files in two modules give two runs" 2 receiver/alpha/x.go processor/beta/x.go
plan "two files in one module give one run" 1 receiver/alpha/x.go receiver/alpha/internal/deep/x.go
plan "a skip-listed module gives no run" 0 processor/logrecombineprocessor/x.go
plan "a non-go file gives no run" 0 receiver/alpha/go.mod receiver/alpha/README.md
plan "no files give no run" 0
plan "a path with the repo prefix maps like one without" 1 tools/otel-collector/receiver/alpha/x.go receiver/alpha/x.go
has_line "the prefixed path maps to the module" "receiver/alpha${tab}./..."

# Real runs through the stub.
run_stub() {
  : >"$SCRATCH/calls"
  STUB_LOG="$SCRATCH/calls" LINT_CMD="$SCRATCH/stub" LINT_ROOT="$TREE" "$LINT" "$@" >"$SCRATCH/out" 2>&1
}

run_stub receiver/alpha/x.go processor/beta/x.go
echo "PASS: a passing stub exits 0"
got="$(grep -c . "$SCRATCH/calls")"
if [ "$got" -eq 2 ] && ! grep -q -- "allow-parallel-runners" "$SCRATCH/calls" && grep -q " run ./\.\.\.$" "$SCRATCH/calls"; then
  echo "PASS: the stub got two plain runs"
else
  echo "FAIL: the stub calls are wrong"
  sed 's/^/    /' "$SCRATCH/calls"
  failures=$((failures + 1))
fi

got=0
STUB_FAIL_IN=receiver/alpha STUB_LOG="$SCRATCH/calls" LINT_CMD="$SCRATCH/stub" LINT_ROOT="$TREE" \
  "$LINT" receiver/alpha/x.go processor/beta/x.go >"$SCRATCH/out" 2>&1 || got=$?
if [ "$got" -ne 0 ] && [ "$(grep -c . "$SCRATCH/calls")" -ge 2 ]; then
  echo "PASS: a failing run exits non-zero and the other run still happens"
else
  echo "FAIL: a failing run (exit $got)"
  failures=$((failures + 1))
fi

if [ "$failures" -ne 0 ]; then
  echo "$failures case(s) failed"
  exit 1
fi
echo "all cases passed"
