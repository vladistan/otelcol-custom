#!/usr/bin/env bash
# Tests check-edge-linux-manifest.sh on fixture manifests with a known result (complete, entry removed,
# replace removed, entry outside the processors list, edge-only receiver elsewhere, manifest absent) and on
# the committed tree. No network.
# Usage: test-check-edge-linux-manifest.sh
# Exit: 0 all pass, 1 a case failed.
set -euo pipefail
unset CDPATH

ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)"
readonly ROOT
readonly CHECK="$ROOT/scripts/check-edge-linux-manifest.sh"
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

# fixture_tree DIR : the two Linux edge manifests, each with the processor entry and its replace, and the
# three other manifests with none of the edge-only receivers.
fixture_tree() {
  mkdir -p "$1"
  cat >"$1/builder-edge.yaml" <<'EOF'
dist:
  name: edge
replaces:
  - github.com/vladistan/otelcol-custom/processor/journaldprocessor => ../../processor/journaldprocessor
  - github.com/vladistan/otelcol-custom/receiver/ipsecreceiver => ../../receiver/ipsecreceiver
  - github.com/vladistan/otelcol-custom/receiver/tcpstatereceiver => ../../receiver/tcpstatereceiver
  - github.com/vladistan/otelcol-custom/receiver/ipmireceiver => ../../receiver/ipmireceiver
  - github.com/bougou/go-ipmi => github.com/bougou/go-ipmi v0.9.2
receivers:
  - gomod: example.com/receiver v0.0.0
  - gomod: github.com/vladistan/otelcol-custom/receiver/ipsecreceiver v0.0.0
  - gomod: github.com/vladistan/otelcol-custom/receiver/tcpstatereceiver v0.0.0
  - gomod: github.com/vladistan/otelcol-custom/receiver/ipmireceiver v0.0.0
processors:
  # Journald
  - gomod: github.com/vladistan/otelcol-custom/processor/journaldprocessor v0.0.0
exporters:
  - gomod: example.com/exporter v0.0.0
EOF
  sed 's/name: edge/name: edge-static/' "$1/builder-edge.yaml" >"$1/builder-edge-static.yaml"
  local other
  for other in builder-gateway.yaml builder-scrape.yaml; do
    printf '%s\n' "receivers:" "  # ipsecreceiver is not built here" "  - gomod: example.com/receiver v0.0.0" >"$1/$other"
  done
}

expect_exit_code "the committed tree passes" 0 "$CHECK"
expect_output "success output says PASS" "^PASS"
expect_output "the edge manifest is named" "builder-edge.yaml"
expect_output "the static edge manifest is named" "builder-edge-static.yaml"

fixture_tree "$SCRATCH/ok"
expect_exit_code "complete fixture manifests pass" 0 "$CHECK" "$SCRATCH/ok"
expect_output "each fixture manifest has a line" "PASS: builder-edge-static.yaml"

for name in builder-edge.yaml builder-edge-static.yaml; do
  fixture_tree "$SCRATCH/no-entry-$name"
  grep -v "gomod: .*journaldprocessor v0" "$SCRATCH/ok/$name" >"$SCRATCH/no-entry-$name/$name"
  expect_exit_code "$name without the processor entry fails" 1 "$CHECK" "$SCRATCH/no-entry-$name"
  expect_output "the failure names $name and the entry" "FAIL: $name lacks the processors entry"

  fixture_tree "$SCRATCH/no-replace-$name"
  grep -v "processor/journaldprocessor =>" "$SCRATCH/ok/$name" >"$SCRATCH/no-replace-$name/$name"
  expect_exit_code "$name without the processor replace fails" 1 "$CHECK" "$SCRATCH/no-replace-$name"
  expect_output "the failure names $name and the replace" "FAIL: $name lacks the replace of .*journaldprocessor"

  fixture_tree "$SCRATCH/outside-$name"
  cat >"$SCRATCH/outside-$name/$name" <<'EOF'
replaces:
  - github.com/vladistan/otelcol-custom/processor/journaldprocessor => ../../processor/journaldprocessor
receivers:
  - gomod: github.com/vladistan/otelcol-custom/processor/journaldprocessor v0.0.0
processors:
  - gomod: example.com/processor v0.0.0
  - gomod: github.com/vladistan/otelcol-custom/receiver/ipsecreceiver v0.0.0
EOF
  expect_exit_code "$name with the entry outside the processors list fails" 1 "$CHECK" "$SCRATCH/outside-$name"
  expect_output "the failure names $name for the misplaced entry" "FAIL: $name lacks the processors entry"
  expect_output "the misplaced ipsec entry is named" "FAIL: $name lacks the receivers entry for .*ipsecreceiver"

  fixture_tree "$SCRATCH/no-ipsec-entry-$name"
  grep -v "gomod: .*ipsecreceiver v0" "$SCRATCH/ok/$name" >"$SCRATCH/no-ipsec-entry-$name/$name"
  expect_exit_code "$name without the ipsec receiver entry fails" 1 "$CHECK" "$SCRATCH/no-ipsec-entry-$name"
  expect_output "the failure names $name and the ipsec entry" "FAIL: $name lacks the receivers entry for .*ipsecreceiver"

  fixture_tree "$SCRATCH/no-ipsec-replace-$name"
  grep -v "receiver/ipsecreceiver =>" "$SCRATCH/ok/$name" >"$SCRATCH/no-ipsec-replace-$name/$name"
  expect_exit_code "$name without the ipsec receiver replace fails" 1 "$CHECK" "$SCRATCH/no-ipsec-replace-$name"
  expect_output "the failure names $name and the ipsec replace" "FAIL: $name lacks the replace of .*ipsecreceiver"

  fixture_tree "$SCRATCH/no-tcpstate-entry-$name"
  grep -v "gomod: .*tcpstatereceiver v0" "$SCRATCH/ok/$name" >"$SCRATCH/no-tcpstate-entry-$name/$name"
  expect_exit_code "$name without the tcpstate receiver entry fails" 1 "$CHECK" "$SCRATCH/no-tcpstate-entry-$name"
  expect_output "the failure names $name and the tcpstate entry" "FAIL: $name lacks the receivers entry for .*tcpstatereceiver"

  fixture_tree "$SCRATCH/no-tcpstate-replace-$name"
  grep -v "receiver/tcpstatereceiver =>" "$SCRATCH/ok/$name" >"$SCRATCH/no-tcpstate-replace-$name/$name"
  expect_exit_code "$name without the tcpstate receiver replace fails" 1 "$CHECK" "$SCRATCH/no-tcpstate-replace-$name"
  expect_output "the failure names $name and the tcpstate replace" "FAIL: $name lacks the replace of .*tcpstatereceiver"

  fixture_tree "$SCRATCH/no-ipmi-entry-$name"
  grep -v "gomod: .*ipmireceiver v0" "$SCRATCH/ok/$name" >"$SCRATCH/no-ipmi-entry-$name/$name"
  expect_exit_code "$name without the ipmi receiver entry fails" 1 "$CHECK" "$SCRATCH/no-ipmi-entry-$name"
  expect_output "the failure names $name and the ipmi entry" "FAIL: $name lacks the receivers entry for .*ipmireceiver"

  fixture_tree "$SCRATCH/no-ipmi-replace-$name"
  grep -v "receiver/ipmireceiver =>" "$SCRATCH/ok/$name" >"$SCRATCH/no-ipmi-replace-$name/$name"
  expect_exit_code "$name without the ipmi receiver replace fails" 1 "$CHECK" "$SCRATCH/no-ipmi-replace-$name"
  expect_output "the failure names $name and the ipmi replace" "FAIL: $name lacks the replace of .*ipmireceiver"

  fixture_tree "$SCRATCH/no-ipmi-pin-$name"
  grep -v "bougou/go-ipmi =>" "$SCRATCH/ok/$name" >"$SCRATCH/no-ipmi-pin-$name/$name"
  expect_exit_code "$name without the go-ipmi pin fails" 1 "$CHECK" "$SCRATCH/no-ipmi-pin-$name"
  expect_output "the failure names $name and the go-ipmi pin" "FAIL: $name lacks the go-ipmi v0.9.2 pin"

  fixture_tree "$SCRATCH/old-ipmi-pin-$name"
  sed 's/go-ipmi v0.9.2/go-ipmi v0.9.1/' "$SCRATCH/ok/$name" >"$SCRATCH/old-ipmi-pin-$name/$name"
  expect_exit_code "$name with another go-ipmi version fails" 1 "$CHECK" "$SCRATCH/old-ipmi-pin-$name"
  expect_output "the failure names $name for the wrong version" "FAIL: $name lacks the go-ipmi v0.9.2 pin"

  fixture_tree "$SCRATCH/with-macmem-$name"
  printf '%s\n' "  - gomod: github.com/vladistan/otelcol-custom/receiver/macmempressurereceiver v0.0.0" >>"$SCRATCH/with-macmem-$name/$name"
  expect_exit_code "$name with the macOS-only macmempressure receiver fails" 1 "$CHECK" "$SCRATCH/with-macmem-$name"
  expect_output "the failure names $name and macmempressurereceiver" "FAIL: $name lacks nothing of the macOS-only macmempressurereceiver"
  fixture_tree "$SCRATCH/with-macboot-$name"
  printf '%s\n' "  - gomod: github.com/vladistan/otelcol-custom/receiver/macbootreceiver v0.0.0" >>"$SCRATCH/with-macboot-$name/$name"
  expect_exit_code "$name with the macOS-only macboot receiver fails" 1 "$CHECK" "$SCRATCH/with-macboot-$name"
  expect_output "the failure names $name and macbootreceiver" "FAIL: $name lacks nothing of the macOS-only macbootreceiver"
  fixture_tree "$SCRATCH/with-heartbeat-$name"
  printf '%s\n' "  - gomod: github.com/vladistan/otelcol-custom/receiver/heartbeatreceiver v0.0.0" >>"$SCRATCH/with-heartbeat-$name/$name"
  expect_exit_code "$name with the macOS-only heartbeat receiver fails" 1 "$CHECK" "$SCRATCH/with-heartbeat-$name"
  expect_output "the failure names $name and heartbeatreceiver" "FAIL: $name lacks nothing of the macOS-only heartbeatreceiver"
  fixture_tree "$SCRATCH/with-macthermal-$name"
  printf '%s\n' "  - gomod: github.com/vladistan/otelcol-custom/receiver/macthermalreceiver v0.0.0" >>"$SCRATCH/with-macthermal-$name/$name"
  expect_exit_code "$name with the macOS-only macthermal receiver fails" 1 "$CHECK" "$SCRATCH/with-macthermal-$name"
  expect_output "the failure names $name and macthermalreceiver" "FAIL: $name lacks nothing of the macOS-only macthermalreceiver"
  fixture_tree "$SCRATCH/with-logstream-$name"
  printf '%s\n' "  - gomod: github.com/vladistan/otelcol-custom/receiver/macoslogstreamreceiver v0.0.0" >>"$SCRATCH/with-logstream-$name/$name"
  expect_exit_code "$name with the macOS-only log stream receiver fails" 1 "$CHECK" "$SCRATCH/with-logstream-$name"
  expect_output "the failure names $name and macoslogstreamreceiver" "FAIL: $name lacks nothing of the macOS-only macoslogstreamreceiver"
done

if sed -n '/^# builder-gateway.yaml/,/^# A replace/p' "$CHECK" | grep -q "macoslogstreamreceiver"; then
  echo "PASS: the Linux guard header forbids macoslogstreamreceiver in the other manifests"
else
  echo "FAIL: the Linux guard header does not name macoslogstreamreceiver for the other manifests"
  failures=$((failures + 1))
fi

if grep -q "macoslogstreamreceiver is intentionally absent" "$CHECK"; then
  echo "PASS: the Linux guard states that macoslogstreamreceiver is intentionally absent"
else
  echo "FAIL: the Linux guard does not state that macoslogstreamreceiver is intentionally absent"
  failures=$((failures + 1))
fi

for name in builder-gateway.yaml builder-scrape.yaml; do
  expect_exit_code "the committed tree passes before the $name cases" 0 "$CHECK"
  expect_output "the committed $name has its own line" "PASS: $name lists none of"
  modules=(ipsecreceiver tcpstatereceiver macmempressurereceiver macbootreceiver heartbeatreceiver macthermalreceiver macoslogstreamreceiver)
  [ "$name" != builder-gateway.yaml ] || modules+=(ipmireceiver)
  for module in "${modules[@]}"; do
    fixture_tree "$SCRATCH/$name-with-$module"
    printf '%s\n' "  - gomod: github.com/vladistan/otelcol-custom/receiver/$module v0.0.0" >>"$SCRATCH/$name-with-$module/$name"
    expect_exit_code "$name with $module fails" 1 "$CHECK" "$SCRATCH/$name-with-$module"
    expect_output "the failure names $name and $module" "FAIL: $name lists the edge-only $module"
  done
  fixture_tree "$SCRATCH/absent-$name"
  rm "$SCRATCH/absent-$name/$name"
  expect_exit_code "a missing $name is a usage error" 2 "$CHECK" "$SCRATCH/absent-$name"
done

fixture_tree "$SCRATCH/one-bad"
grep -v "gomod: .*journaldprocessor v0" "$SCRATCH/ok/builder-edge.yaml" >"$SCRATCH/one-bad/builder-edge.yaml"
expect_exit_code "one bad manifest fails the run" 1 "$CHECK" "$SCRATCH/one-bad"
expect_output "the other manifest still passes" "PASS: builder-edge-static.yaml"

fixture_tree "$SCRATCH/absent-manifest"
rm "$SCRATCH/absent-manifest/builder-edge-static.yaml"
expect_exit_code "a missing manifest is a usage error" 2 "$CHECK" "$SCRATCH/absent-manifest"
expect_output "the usage error names the manifest" "builder-edge-static.yaml"

expect_exit_code "a missing directory is a usage error" 2 "$CHECK" "$SCRATCH/absent"
expect_exit_code "two arguments are a usage error" 2 "$CHECK" a b

if [ "$failures" -ne 0 ]; then
  echo "$failures case(s) failed"
  exit 1
fi
echo "all cases passed"
