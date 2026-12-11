#!/usr/bin/env bash
# Tests check-edge-freebsd-manifest.sh on the committed manifests and on
# scratch copies with one component added or removed. No network.
# Usage: test-check-edge-freebsd-manifest.sh
# Exit: 0 all pass, 1 a case failed.
set -euo pipefail
unset CDPATH

ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)"
readonly ROOT
readonly CHECK="$ROOT/scripts/check-edge-freebsd-manifest.sh"
readonly FREEBSD="$ROOT/builder-edge-freebsd.yaml"
readonly STATIC="$ROOT/builder-edge-static.yaml"
SCRATCH="$(mktemp -d)"
readonly SCRATCH
trap 'rm -rf "$SCRATCH"' EXIT

failures=0

# expect_exit_code NAME WANT_CODE CMD... : runs CMD, compares its exit code.
# The command output stays in $SCRATCH/out for expect_output.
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

# expect_output NAME PATTERN : the last command output contains PATTERN.
expect_output() {
  if grep -q -- "$2" "$SCRATCH/out"; then
    echo "PASS: $1"
  else
    echo "FAIL: $1 (no match for $2)"
    sed 's/^/    /' "$SCRATCH/out"
    failures=$((failures + 1))
  fi
}

expect_exit_code "the committed manifests pass" 0 "$CHECK"
expect_output "success output says PASS" "^PASS"

cp "$FREEBSD" "$SCRATCH/extra.yaml"
sed -i.bak '/^exporters:/a\
  - gomod: go.opentelemetry.io/collector/exporter/nopexporter v0.166.0' "$SCRATCH/extra.yaml"
expect_exit_code "an unlisted added component fails" 1 "$CHECK" "$SCRATCH/extra.yaml" "$STATIC"
expect_output "the added component is named" "nopexporter"

grep -v "filelogreceiver" "$FREEBSD" >"$SCRATCH/missing.yaml"
expect_exit_code "a component missing from the FreeBSD manifest fails" 1 "$CHECK" "$SCRATCH/missing.yaml" "$STATIC"
expect_output "the removed filelog is named" "unexpected removal: .*filelogreceiver"

for name in journaldreceiver journaldprocessor dockerstatsreceiver k8sattributesprocessor psireceiver ethtoolreceiver pvereceiver snmpreceiver netflowreceiver receivercreator mongodbreceiver mysqlreceiver nginxreceiver postgresqlreceiver rabbitmqreceiver redisreceiver iscsireceiver idracreceiver megaraidreceiver inventoryreceiver ksmreceiver tcpstatereceiver; do
  cp "$FREEBSD" "$SCRATCH/with-$name.yaml"
  case "$name" in
  *processor) section=processors ;;
  *) section=receivers ;;
  esac
  case "$name" in
  journaldprocessor | pvereceiver | psireceiver | ethtoolreceiver | iscsireceiver | idracreceiver | megaraidreceiver | inventoryreceiver | ksmreceiver | tcpstatereceiver)
    module="github.com/vladistan/otelcol-custom/${section%s}/$name v0.0.0"
    ;;
  *)
    module="github.com/open-telemetry/opentelemetry-collector-contrib/${section%s}/$name v0.166.0"
    ;;
  esac
  sed -i.bak "/^$section:/a\\
  - gomod: $module" "$SCRATCH/with-$name.yaml"
  expect_exit_code "$name on the FreeBSD edge fails" 1 "$CHECK" "$SCRATCH/with-$name.yaml" "$STATIC"
  expect_output "$name is named as a missing removal" "expected removal is missing: .*$name"

  grep -v "$name" "$STATIC" >"$SCRATCH/static-no-$name.yaml"
  expect_exit_code "$name no longer in static fails" 1 "$CHECK" "$FREEBSD" "$SCRATCH/static-no-$name.yaml"
  expect_output "the lost removal of $name is named" "expected removal is missing: .*$name"
done

# smart runs on FreeBSD, with the two libraries it builds on.
for line in "receiver/smartreceiver v0.0.0" "receiver/smartreceiver =>" "receiver/smartdecode =>" "receiver/hwschema =>"; do
  grep -v "$line" "$FREEBSD" >"$SCRATCH/no-smart.yaml"
  expect_exit_code "a FreeBSD manifest without '$line' fails" 1 "$CHECK" "$SCRATCH/no-smart.yaml" "$STATIC"
  expect_output "the missing '$line' is named" "unexpected removal: .*${line%% *}"
done

# The patched netflow receiver is a local copy: its replace line leaves with the receiver.
grep -v "netflowreceiver =>" "$STATIC" >"$SCRATCH/static-no-netflow-replace.yaml"
expect_exit_code "the netflow replace no longer removed from static fails" 1 "$CHECK" "$FREEBSD" "$SCRATCH/static-no-netflow-replace.yaml"
expect_output "the missing netflow replace removal is named" "expected removal is missing: replace:.*netflowreceiver"

cp "$FREEBSD" "$SCRATCH/with-macmem.yaml"
printf '%s\n' "  - gomod: github.com/vladistan/otelcol-custom/receiver/macmempressurereceiver v0.0.0" >>"$SCRATCH/with-macmem.yaml"
expect_exit_code "the macOS-only macmempressurereceiver on the FreeBSD edge fails" 1 "$CHECK" "$SCRATCH/with-macmem.yaml" "$STATIC"
expect_output "macmempressurereceiver is named as an unexpected addition" "unexpected addition: .*macmempressurereceiver"
cp "$FREEBSD" "$SCRATCH/with-macboot.yaml"
printf '%s\n' "  - gomod: github.com/vladistan/otelcol-custom/receiver/macbootreceiver v0.0.0" >>"$SCRATCH/with-macboot.yaml"
expect_exit_code "the macOS-only macbootreceiver on the FreeBSD edge fails" 1 "$CHECK" "$SCRATCH/with-macboot.yaml" "$STATIC"
expect_output "macbootreceiver is named as an unexpected addition" "unexpected addition: .*macbootreceiver"

cp "$FREEBSD" "$SCRATCH/with-heartbeat.yaml"
printf '%s\n' "  - gomod: github.com/vladistan/otelcol-custom/receiver/heartbeatreceiver v0.0.0" >>"$SCRATCH/with-heartbeat.yaml"
expect_exit_code "the macOS-only heartbeatreceiver on the FreeBSD edge fails" 1 "$CHECK" "$SCRATCH/with-heartbeat.yaml" "$STATIC"
expect_output "heartbeatreceiver is named as an unexpected addition" "unexpected addition: .*heartbeatreceiver"

if grep -q "tcpstatereceiver is intentionally absent" "$CHECK"; then
  echo "PASS: the FreeBSD guard states that tcpstatereceiver is intentionally absent"
else
  echo "FAIL: the FreeBSD guard does not state that tcpstatereceiver is intentionally absent"
  failures=$((failures + 1))
fi

if grep -q "macoslogstreamreceiver is intentionally absent" "$CHECK"; then
  echo "PASS: the FreeBSD guard states that macoslogstreamreceiver is intentionally absent"
else
  echo "FAIL: the FreeBSD guard does not state that macoslogstreamreceiver is intentionally absent"
  failures=$((failures + 1))
fi

cp "$FREEBSD" "$SCRATCH/with-logstream.yaml"
printf '%s\n' "  - gomod: github.com/vladistan/otelcol-custom/receiver/macoslogstreamreceiver v0.0.0" >>"$SCRATCH/with-logstream.yaml"
expect_exit_code "the macOS-only macoslogstreamreceiver on the FreeBSD edge fails" 1 "$CHECK" "$SCRATCH/with-logstream.yaml" "$STATIC"
expect_output "macoslogstreamreceiver is named as an unexpected addition" "unexpected addition: .*macoslogstreamreceiver"

cp "$FREEBSD" "$SCRATCH/with-macthermal.yaml"
printf '%s\n' "  - gomod: github.com/vladistan/otelcol-custom/receiver/macthermalreceiver v0.0.0" >>"$SCRATCH/with-macthermal.yaml"
expect_exit_code "the macOS-only macthermalreceiver on the FreeBSD edge fails" 1 "$CHECK" "$SCRATCH/with-macthermal.yaml" "$STATIC"
expect_output "macthermalreceiver is named as an unexpected addition" "unexpected addition: .*macthermalreceiver"

grep -v "hwmonreceiver" "$FREEBSD" >"$SCRATCH/no-hwmon.yaml"
expect_exit_code "a FreeBSD manifest without hwmon fails" 1 "$CHECK" "$SCRATCH/no-hwmon.yaml" "$STATIC"
expect_output "the missing hwmon is named" "unexpected removal: .*hwmonreceiver"

grep -q "zfskstatreceiver" "$FREEBSD" && echo "PASS: the FreeBSD manifest lists zfskstatreceiver" || {
  echo "FAIL: the FreeBSD manifest does not list zfskstatreceiver"
  failures=$((failures + 1))
}

for other in builder-edge-windows.yaml builder-gateway.yaml builder-scrape.yaml; do
  if grep -q "builder-edge-freebsd\|edge-freebsd" "$ROOT/$other"; then
    echo "FAIL: $other mentions the FreeBSD build"
    failures=$((failures + 1))
  else
    echo "PASS: $other does not mention the FreeBSD build"
  fi
done

expect_exit_code "a missing manifest is a usage error" 2 "$CHECK" "$SCRATCH/absent.yaml"
expect_output "usage error names the file" "absent.yaml"

[ "$failures" -eq 0 ]
