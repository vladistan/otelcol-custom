#!/usr/bin/env bash
# Checks the macOS edge files: plist, launcher, install note, recipes, README, CHANGELOG.
# Nothing is installed or loaded; no network, no Docker, no collector started.

# Usage: test-macos-edge.sh
# Exit: 0 all pass, 1 a case failed.
set -euo pipefail
unset CDPATH

ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)"
readonly ROOT
cd "$ROOT"
readonly PLIST="$ROOT/deploy/macos/com.example.otelcol-edge.plist"
readonly LAUNCH="$ROOT/deploy/macos/otelcol-edge-launch"
readonly DOC="$ROOT/docs/macos-edge.md"
readonly CONFIG="$ROOT/test/configs/macos-edge.yaml"
SCRATCH="$(mktemp -d)"
readonly SCRATCH
trap 'chmod -R u+rwx "$SCRATCH" 2>/dev/null; rm -rf "$SCRATCH"' EXIT

failures=0
pass() { echo "PASS: $1"; }
fail() {
  echo "FAIL: $1"
  failures=$((failures + 1))
}
expect_grep() {
  if grep -Eq -- "$2" "$3"; then pass "$1"; else fail "$1 (no match for $2 in ${3##*/})"; fi
}
expect_no_grep() {
  if grep -Eq -- "$2" "$3"; then fail "$1 (found $2 in ${3##*/})"; else pass "$1"; fi
}

# The plist.
if command -v plutil >/dev/null 2>&1; then
  if plutil -lint "$PLIST" >/dev/null; then pass "the plist is valid"; else fail "the plist is not valid"; fi
fi
expect_grep "the plist runs as root" '<key>UserName</key>[[:space:]]*<string>root</string>' <(tr '\n' ' ' <"$PLIST")
expect_grep "the plist starts at load" '<key>RunAtLoad</key>[[:space:]]*<true/>' <(tr '\n' ' ' <"$PLIST")
expect_grep "the plist keeps the service alive" '<key>KeepAlive</key>[[:space:]]*<true/>' <(tr '\n' ' ' <"$PLIST")
expect_grep "the plist runs the launcher" '<string>/usr/local/libexec/otelcol-edge-launch</string>' "$PLIST"
expect_grep "the plist logs to a file" 'StandardErrorPath' "$PLIST"

# The launcher: a stub collector prints its arguments.
cat >"$SCRATCH/stub" <<'EOF'
#!/bin/sh
echo "stub $*"
EOF
chmod +x "$SCRATCH/stub"
mkdir -p "$SCRATCH/good" "$SCRATCH/bad" "$SCRATCH/also-bad"
chmod 000 "$SCRATCH/bad" "$SCRATCH/also-bad"
if [ "$(id -u)" -eq 0 ]; then
  echo "SKIP: the launcher cases need a user that chmod 000 locks out (not root)"
  skip_launcher=1
fi
if [ -z "${skip_launcher:-}" ]; then
  OTELCOL_EDGE_BIN="$SCRATCH/stub" OTELCOL_EDGE_CONFIG="$SCRATCH/c.yaml" \
    OTELCOL_EDGE_REPORT_DIRS="$SCRATCH/good $SCRATCH/bad $SCRATCH/missing $SCRATCH/also-bad" \
    "$LAUNCH" >"$SCRATCH/out" 2>"$SCRATCH/err" || fail "the launcher failed"
  expect_grep "the launcher runs the collector with the config" "^stub --config=$SCRATCH/c.yaml\$" "$SCRATCH/out"
  expect_grep "the launcher warns for the unreadable folder" "WARN .*cannot read $SCRATCH/bad;" "$SCRATCH/err"
  expect_grep "the launcher warns for the second unreadable folder" "WARN .*cannot read $SCRATCH/also-bad;" "$SCRATCH/err"
  expect_no_grep "the launcher is silent for a readable folder" "$SCRATCH/good" "$SCRATCH/err"
  expect_no_grep "the launcher is silent for a missing folder" "$SCRATCH/missing" "$SCRATCH/err"
  if [ "$(grep -c WARN "$SCRATCH/err")" -eq 2 ]; then pass "one WARN for each unreadable folder"; else fail "the warning count is not 2"; fi
fi

# The sample config names the same folders as the launcher.
for dir in '[ :-]/Library/Logs/DiagnosticReports' '/Users/\*/Library/Logs/DiagnosticReports'; do
  expect_grep "the sample reads $dir" "$dir" "$CONFIG"
  expect_grep "the launcher checks $dir" "$dir" "$LAUNCH"
done

# Memory pressure: the receiver runs in the metrics pipeline and the counter-based utilization is off.
expect_grep "the sample has the macmempressure receiver" '^  macmempressure:' "$CONFIG"
expect_grep "the metrics pipeline reads macmempressure" 'receivers: \[.*macmempressure.*\]' "$CONFIG"
expect_grep "the sample turns system.memory.utilization off" 'system\.memory\.utilization:[[:space:]]+enabled: false' <(tr '\n' ' ' <"$CONFIG")

# Boot record: one receiver feeds a metrics and a logs pipeline of its own.
expect_grep "the sample has the macboot receiver" '^  macboot:' "$CONFIG"
expect_grep "the boot metrics pipeline reads macboot" '^    metrics/macos_boot:' "$CONFIG"
expect_grep "the boot logs pipeline reads macboot" '^    logs/macos_boot:' "$CONFIG"
expect_grep "the boot pipelines take macboot" 'receivers: \[macboot\]' "$CONFIG"
# Heartbeat: the receiver has its own metrics pipeline.
expect_grep "the sample has the heartbeat receiver" '^  heartbeat:' "$CONFIG"
expect_grep "the heartbeat pipeline reads heartbeat" 'receivers: \[heartbeat\]' "$CONFIG"

# Thermal: the receiver runs in the metrics pipeline every 15 s, and the build has CGO on for IOKit.
expect_grep "the sample has the macthermal receiver" '^  macthermal:' "$CONFIG"
expect_grep "the metrics pipeline reads macthermal" 'receivers: \[.*macthermal.*\]' "$CONFIG"
expect_grep "the sample scrapes macthermal every 15 s" 'collection_interval: 15s' <(sed -n '/^  macthermal:/,/^  [a-z_]*:/p' "$CONFIG")

# The install note.
expect_grep "the note states the root account" 'root' "$DOC"
expect_grep "the note names the plist path" '/Library/LaunchDaemons/com\.example\.otelcol-edge\.plist' "$DOC"
expect_grep "the note names the launcher" '/usr/local/libexec/otelcol-edge-launch' "$DOC"
expect_grep "the note names the config path" '/usr/local/etc/otelcol-edge/config\.yaml' "$DOC"
expect_grep "the note says the install needs the user's own go" 'typed go' "$DOC"
expect_grep "the note says what ~ means" '/Users/\*/Library/Logs/DiagnosticReports' "$DOC"
expect_grep "the note names the unified log predicate" 'messageType' "$DOC"
expect_grep "the note names the log stream receiver" 'macos_log_stream' "$DOC"
expect_grep "the note lists the log stream counters" 'otelcol_macos_log_stream_dropped_notices' "$DOC"

# Recipes, README and CHANGELOG.
just -n build-edge-darwin >"$SCRATCH/recipe" 2>&1 || fail "just has no build-edge-darwin"
expect_grep "the build recipe uses the darwin manifest" 'builder-edge-darwin\.yaml' "$SCRATCH/recipe"
expect_grep "the build recipe builds for darwin/amd64" 'GOOS=darwin GOARCH=amd64' "$SCRATCH/recipe"
expect_grep "the build recipe turns CGO on for IOKit" 'CGO_ENABLED=1' "$SCRATCH/recipe"
expect_no_grep "the build recipe does not turn CGO off" 'CGO_ENABLED=0' "$SCRATCH/recipe"
expect_grep "the note says the build runs with CGO on" 'CGO on' "$DOC"
expect_grep "the note lists the thermal metrics" 'system\.fan\.speed' "$DOC"
expect_grep "the note lists the SMC keys" 'FNum' "$DOC"
expect_grep "the README has a macOS section" '^### macOS edge' README.md
expect_grep "the README links the note" 'docs/macos-edge\.md' README.md
expect_grep "the CHANGELOG has the macOS entry" 'macOS edge collector' CHANGELOG.md

if [ "$failures" -gt 0 ]; then
  echo "$failures case(s) failed"
  exit 1
fi
echo "all cases passed"
