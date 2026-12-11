#!/usr/bin/env bash
# Tests check-edge-darwin-manifest.sh on the committed manifest and on scratch
# copies with one component added or removed. No network.
# Usage: test-check-edge-darwin-manifest.sh
# Exit: 0 all pass, 1 a case failed.
set -euo pipefail
unset CDPATH

ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)"
readonly ROOT
readonly CHECK="$ROOT/scripts/check-edge-darwin-manifest.sh"
readonly DARWIN="$ROOT/builder-edge-darwin.yaml"
SCRATCH="$(mktemp -d)"
readonly SCRATCH
trap 'rm -rf "$SCRATCH"' EXIT

failures=0

# expect_exit_code NAME WANT_CODE CMD... : the output stays in $SCRATCH/out for expect_output.
expect_exit_code() {
  local name="$1" want="$2" got=0
  shift 2
  "$@" >"$SCRATCH/out" 2>&1 || got=$?
  if [ "$got" -eq "$want" ]; then
    echo "PASS: $name"
  else
    echo "FAIL: $name (want exit code $want, got $got)"
    sed 's/^/    /' "$SCRATCH/out"
    failures=$((failures + 1))
  fi
}

expect_output() {
  if grep -q -- "$2" "$SCRATCH/out"; then
    echo "PASS: $1"
  else
    echo "FAIL: $1 (no match for $2)"
    sed 's/^/    /' "$SCRATCH/out"
    failures=$((failures + 1))
  fi
}

expect_exit_code "the committed manifest passes" 0 "$CHECK"
expect_output "success output says PASS" "^PASS"

cp "$DARWIN" "$SCRATCH/extra.yaml"
sed -i.bak '/^exporters:/a\
  - gomod: go.opentelemetry.io/collector/exporter/nopexporter v0.166.0' "$SCRATCH/extra.yaml"
expect_exit_code "an unlisted added component fails" 1 "$CHECK" "$SCRATCH/extra.yaml"
expect_output "the added component is named" "unexpected component: .*nopexporter"

grep -v "filelogreceiver" "$DARWIN" >"$SCRATCH/missing.yaml"
expect_exit_code "a component missing from the manifest fails" 1 "$CHECK" "$SCRATCH/missing.yaml"
expect_output "the missing filelog is named" "missing: .*filelogreceiver"

grep -v "macmempressurereceiver" "$DARWIN" >"$SCRATCH/no-macmem.yaml"
expect_exit_code "a manifest without macmempressurereceiver fails" 1 "$CHECK" "$SCRATCH/no-macmem.yaml"
expect_output "the missing macmempressurereceiver is named" "missing: .*macmempressurereceiver"

grep -q "receiver/macmempressurereceiver => ../../receiver/macmempressurereceiver" "$DARWIN" &&
  echo "PASS: the darwin manifest replaces macmempressurereceiver with the local module" || {
  echo "FAIL: the darwin manifest lacks the macmempressurereceiver replace"
  failures=$((failures + 1))
}

grep -v "macbootreceiver" "$DARWIN" >"$SCRATCH/no-macboot.yaml"
expect_exit_code "a manifest without macbootreceiver fails" 1 "$CHECK" "$SCRATCH/no-macboot.yaml"
expect_output "the missing macbootreceiver is named" "missing: .*macbootreceiver"

grep -q "receiver/macbootreceiver => ../../receiver/macbootreceiver" "$DARWIN" &&
  echo "PASS: the darwin manifest replaces macbootreceiver with the local module" || {
  echo "FAIL: the darwin manifest lacks the macbootreceiver replace"
  failures=$((failures + 1))
}

grep -v "heartbeatreceiver" "$DARWIN" >"$SCRATCH/no-heartbeat.yaml"
expect_exit_code "a manifest without heartbeatreceiver fails" 1 "$CHECK" "$SCRATCH/no-heartbeat.yaml"
expect_output "the missing heartbeatreceiver is named" "missing: .*heartbeatreceiver"

grep -q "receiver/heartbeatreceiver => ../../receiver/heartbeatreceiver" "$DARWIN" &&
  echo "PASS: the darwin manifest replaces heartbeatreceiver with the local module" || {
  echo "FAIL: the darwin manifest lacks the heartbeatreceiver replace"
  failures=$((failures + 1))
}

grep -v "tcpstatereceiver" "$DARWIN" >"$SCRATCH/no-tcpstate.yaml"
expect_exit_code "a manifest without tcpstatereceiver fails" 1 "$CHECK" "$SCRATCH/no-tcpstate.yaml"
expect_output "the missing tcpstatereceiver is named" "missing: .*tcpstatereceiver"

grep -q "receiver/tcpstatereceiver => ../../receiver/tcpstatereceiver" "$DARWIN" &&
  echo "PASS: the darwin manifest replaces tcpstatereceiver with the local module" || {
  echo "FAIL: the darwin manifest lacks the tcpstatereceiver replace"
  failures=$((failures + 1))
}

grep -v "macthermalreceiver" "$DARWIN" >"$SCRATCH/no-macthermal.yaml"
expect_exit_code "a manifest without macthermalreceiver fails" 1 "$CHECK" "$SCRATCH/no-macthermal.yaml"
expect_output "the missing macthermalreceiver is named" "missing: .*macthermalreceiver"

grep -q "receiver/macthermalreceiver => ../../receiver/macthermalreceiver" "$DARWIN" &&
  echo "PASS: the darwin manifest replaces macthermalreceiver with the local module" || {
  echo "FAIL: the darwin manifest lacks the macthermalreceiver replace"
  failures=$((failures + 1))
}

grep -v "macoslogstreamreceiver" "$DARWIN" >"$SCRATCH/no-logstream.yaml"
expect_exit_code "a manifest without macoslogstreamreceiver fails" 1 "$CHECK" "$SCRATCH/no-logstream.yaml"
expect_output "the missing macoslogstreamreceiver is named" "missing: .*macoslogstreamreceiver"

grep -q "receiver/macoslogstreamreceiver => ../../receiver/macoslogstreamreceiver" "$DARWIN" &&
  echo "PASS: the darwin manifest replaces macoslogstreamreceiver with the local module" || {
  echo "FAIL: the darwin manifest lacks the macoslogstreamreceiver replace"
  failures=$((failures + 1))
}

cp "$DARWIN" "$SCRATCH/with-unified.yaml"
sed -i.bak '/^receivers:/a\
  - gomod: github.com/open-telemetry/opentelemetry-collector-contrib/receiver/macosunifiedloggingreceiver v0.166.0' "$SCRATCH/with-unified.yaml"
expect_exit_code "the replaced macosunifiedlogging receiver fails" 1 "$CHECK" "$SCRATCH/with-unified.yaml"
expect_output "macosunifiedloggingreceiver is named as unexpected" "unexpected component: .*macosunifiedloggingreceiver"

for name in psireceiver ethtoolreceiver smartreceiver hwmonreceiver ksmreceiver zfskstatreceiver ipmireceiver iscsireceiver megaraidreceiver pvereceiver gpureceiver journaldreceiver; do
  cp "$DARWIN" "$SCRATCH/with-$name.yaml"
  sed -i.bak "/^receivers:/a\\
  - gomod: github.com/vladistan/otelcol-custom/receiver/$name v0.0.0" "$SCRATCH/with-$name.yaml"
  expect_exit_code "$name in the manifest fails" 1 "$CHECK" "$SCRATCH/with-$name.yaml"
  expect_output "$name is named as Linux-only" "Linux-only component in the macOS manifest: $name"
done

expect_exit_code "a missing manifest is a usage error" 2 "$CHECK" "$SCRATCH/none.yaml"

if [ "$failures" -gt 0 ]; then
  echo "$failures case(s) failed"
  exit 1
fi
echo "all cases passed"
