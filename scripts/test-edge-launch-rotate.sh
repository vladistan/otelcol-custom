#!/usr/bin/env bash
# Checks the log rotation in deploy/macos/otelcol-edge-launch with a stub collector.
# Every file lives in a temp directory; nothing is installed or loaded.
#
# Usage: test-edge-launch-rotate.sh
# Exit: 0 all pass, 1 a case failed.
set -euo pipefail
unset CDPATH

ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)"
readonly ROOT
SCRATCH="$(mktemp -d)"
readonly SCRATCH
# One copy of the launcher, so a process search finds only this run.
readonly LAUNCH="$SCRATCH/otelcol-edge-launch"
cp "$ROOT/deploy/macos/otelcol-edge-launch" "$LAUNCH"
chmod +x "$LAUNCH"
# shellcheck disable=SC2154 # s is the loop variable inside the trap string
trap 'for s in "$SCRATCH"/case.*/; do touch "${s}stop"; done; rm -rf "$SCRATCH"' EXIT

failures=0
pass() { echo "PASS: $1"; }
fail() {
  echo "FAIL: $1"
  failures=$((failures + 1))
}
check() {
  local name=$1
  shift
  if "$@" >/dev/null 2>&1; then pass "$name"; else fail "$name"; fi
}

# wait_until SECONDS COMMAND...: polls a quarter second apart.
wait_until() {
  local limit=$(($1 * 4)) n=0
  shift
  until "$@" >/dev/null 2>&1; do
    n=$((n + 1))
    [ "$n" -le "$limit" ] || return 1
    sleep 0.25
  done
}

# new_case sets D to a fresh directory with a stub collector that runs until D/stop exists.
new_case() {
  D="$(mktemp -d "$SCRATCH/case.XXXXXX")"
  cat >"$D/stub" <<'EOF'
#!/bin/sh
while [ ! -e "$STOPFILE" ]; do sleep 0.2; done
EOF
  chmod +x "$D/stub"
  mkdir "$D/bin"
}

# make_log FILE LINES writes numbered lines of 50 bytes; the last one ends in a newline.
make_log() {
  local i
  : >"$1"
  for ((i = 1; i <= $2; i++)); do printf 'line %03d xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx\n' "$i" >>"$1"; done
}

# start_launcher runs the launcher with one-second checks and a 1000 byte limit.
start_launcher() {
  STOPFILE="$D/stop" OTELCOL_EDGE_BIN="$D/stub" OTELCOL_EDGE_CONFIG="$D/c.yaml" \
    OTELCOL_EDGE_REPORT_DIRS="$D/none" OTELCOL_EDGE_LOG="$D/log" \
    OTELCOL_EDGE_LOG_MAX_BYTES=1000 OTELCOL_EDGE_LOG_CHECK_SECS="${CHECK_SECS:-1}" \
    PATH="${EXTRA_PATH:+$EXTRA_PATH:}$PATH" \
    "$LAUNCH" >"$D/out" 2>"$D/err" &
  pid=$!
}
stop_launcher() {
  touch "$D/stop"
  wait "$pid" 2>/dev/null || true
}
inode() { ls -i "$1" | awk '{print $1}'; }
gz_is() { [ "$(gunzip -c "$1")" = "$2" ]; }
gone() { ! pgrep -f -- "$LAUNCH"; }

# A log under the limit is left alone.
new_case
make_log "$D/log" 10
cp "$D/log" "$D/orig"
start_launcher
sleep 3
stop_launcher
check "a log under the limit is not changed" cmp -s "$D/log" "$D/orig"
check "a log under the limit makes no archive" test ! -e "$D/log.1.gz"

# A log over the limit is archived and truncated in place.
new_case
make_log "$D/log" 40
cp "$D/log" "$D/orig"
before="$(inode "$D/log")"
start_launcher
check "a log over the limit gets an archive" wait_until 8 test -s "$D/log.1.gz"
stop_launcher
check "the archive holds the whole log, last line included" bash -c 'gunzip -c "$1" | cmp -s - "$2"' _ "$D/log.1.gz" "$D/orig"
check "the live log is empty after the copy" test ! -s "$D/log"
check "the live log keeps its inode" test "$(inode "$D/log")" = "$before"
check "the launcher says it rotated" grep -q 'INFO otelcol-edge-launch: rotated' "$D/err"

# Archives shift up and only five are kept.
new_case
for i in 1 2 3 4 5; do printf 'old%s' "$i" | gzip -c >"$D/log.$i.gz"; done
make_log "$D/log" 40
cp "$D/log" "$D/orig"
start_launcher
check "the newest archive is the rotated log" wait_until 8 bash -c 'gunzip -c "$1" | cmp -s - "$2"' _ "$D/log.1.gz" "$D/orig"
stop_launcher
for i in 1 2 3 4; do
  check "archive $i moved to $((i + 1))" gz_is "$D/log.$((i + 1)).gz" "old$i"
done
check "the oldest archive is dropped" test ! -e "$D/log.6.gz"
check "no temporary file is left" test "$(find "$D" -name 'log*' | wc -l | tr -d ' ')" -eq 6

# A failing gzip leaves the log and the archives as they were.
new_case
printf '#!/bin/sh\nexit 1\n' >"$D/bin/gzip"
chmod +x "$D/bin/gzip"
printf 'old1' | gzip -c >"$D/log.1.gz"
make_log "$D/log" 40
cp "$D/log" "$D/orig"
EXTRA_PATH="$D/bin" start_launcher
check "a failed gzip is reported" wait_until 8 grep -q 'WARN otelcol-edge-launch: cannot compress' "$D/err"
stop_launcher
check "a failed gzip leaves the live log untouched" cmp -s "$D/log" "$D/orig"
check "a failed gzip leaves the archive untouched" gz_is "$D/log.1.gz" old1
check "a failed gzip leaves no other file" test "$(find "$D" -name 'log*' | wc -l | tr -d ' ')" -eq 2

# A failing mv before the truncate leaves the log as it was.
new_case
printf '#!/bin/sh\nexit 1\n' >"$D/bin/mv"
chmod +x "$D/bin/mv"
make_log "$D/log" 40
cp "$D/log" "$D/orig"
EXTRA_PATH="$D/bin" start_launcher
check "a failed mv is reported" wait_until 8 grep -q 'WARN otelcol-edge-launch: cannot store' "$D/err"
stop_launcher
check "a failed mv leaves the live log untouched" cmp -s "$D/log" "$D/orig"
check "a failed mv leaves no other file" test "$(find "$D" -name 'log*' | wc -l | tr -d ' ')" -eq 1

# A bad setting is reported and the default is used.
new_case
CHECK_SECS=abc start_launcher
check "a bad check interval is reported" wait_until 4 grep -q 'WARN otelcol-edge-launch: OTELCOL_EDGE_LOG_CHECK_SECS' "$D/err"
stop_launcher

# The loop ends with the launcher.
new_case
start_launcher
check "the loop runs while the launcher runs" wait_until 4 pgrep -f -- "$LAUNCH"
stop_launcher
check "the loop ends when the launcher ends" wait_until 15 gone

if [ "$failures" -gt 0 ]; then
  echo "$failures case(s) failed"
  exit 1
fi
echo "all cases passed"
