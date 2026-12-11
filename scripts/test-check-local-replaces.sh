#!/usr/bin/env bash
# Tests check-local-replaces.sh on the committed tree and on scratch copies with a
# replace removed, pointed at a missing directory or at a module of another name.
# No network.
# Usage: test-check-local-replaces.sh
# Exit: 0 all pass, 1 a case failed.
set -euo pipefail
unset CDPATH

ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)"
readonly ROOT
readonly CHECK="$ROOT/scripts/check-local-replaces.sh"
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

# expect_output_absent NAME PATTERN : the last command output does not contain PATTERN.
expect_output_absent() {
  if grep -q -- "$2" "$SCRATCH/out"; then
    echo "FAIL: $1 (unexpected match for $2)"
    sed 's/^/    /' "$SCRATCH/out"
    failures=$((failures + 1))
  else
    echo "PASS: $1"
  fi
}

# scratch_tree DIR : the committed manifests and the go.mod of every module directory they point to.
scratch_tree() {
  mkdir -p "$1"
  cp "$ROOT"/builder-*.yaml "$1/"
  local target
  mkdir -p "$1/cmd/otelcol-custom"
  cp "$ROOT"/cmd/otelcol-custom/*.go "$1/cmd/otelcol-custom/"
  rm -f "$1"/cmd/otelcol-custom/*_test.go
  while read -r target; do
    mkdir -p "$1/$target"
    cp "$ROOT/$target/go.mod" "$1/$target/go.mod"
  done < <(sed -nE 's#^[[:space:]]*-[[:space:]]+[^[:space:]]+[[:space:]]+=>[[:space:]]+\.\./\.\./([^[:space:]]+)[[:space:]]*$#\1#p' "$ROOT"/builder-*.yaml | sort -u)
}

expect_exit_code "the committed tree passes" 0 "$CHECK"
expect_output "success output says PASS" "^PASS"

scratch_tree "$SCRATCH/copy"
expect_exit_code "a scratch copy of the tree passes" 0 "$CHECK" "$SCRATCH/copy"

scratch_tree "$SCRATCH/no-gcp"
grep -v "googlecloudmonitoringreceiver =>" "$ROOT/builder-scrape.yaml" >"$SCRATCH/no-gcp/builder-scrape.yaml"
expect_exit_code "a scrape manifest without the Cloud Monitoring replace fails" 1 "$CHECK" "$SCRATCH/no-gcp"
expect_output "the missing replace names the module" "googlecloudmonitoringreceiver"

scratch_tree "$SCRATCH/no-alb-encoding"
grep -v "awslogsencodingextension =>" "$ROOT/builder-scrape.yaml" >"$SCRATCH/no-alb-encoding/builder-scrape.yaml"
expect_exit_code "a scrape manifest without the AWS logs encoding replace fails" 1 "$CHECK" "$SCRATCH/no-alb-encoding"
expect_output "the missing encoding replace names the module" "awslogsencodingextension"

scratch_tree "$SCRATCH/no-pve-replace"
grep -v "pvereceiver =>" "$ROOT/builder-scrape.yaml" >"$SCRATCH/no-pve-replace/builder-scrape.yaml"
expect_exit_code "a scrape manifest without the pve replace fails" 1 "$CHECK" "$SCRATCH/no-pve-replace"
expect_output "the missing pve replace is named as a replace" "does not replace .*pvereceiver"
expect_output_absent "the pve receiver line is still found" "does not list the receiver .*pvereceiver"

scratch_tree "$SCRATCH/no-pve"
grep -v "gomod: .*pvereceiver" "$ROOT/builder-scrape.yaml" >"$SCRATCH/no-pve/builder-scrape.yaml"
expect_exit_code "a scrape manifest without the pve receiver entry fails" 1 "$CHECK" "$SCRATCH/no-pve"
expect_output "the missing pve entry is named as a receiver" "does not list the receiver .*pvereceiver"
expect_output_absent "the pve replace is still found" "does not replace .*pvereceiver"

scratch_tree "$SCRATCH/no-snmp"
grep -v "snmpreceiver" "$ROOT/builder-scrape.yaml" >"$SCRATCH/no-snmp/builder-scrape.yaml"
expect_exit_code "a scrape manifest without the snmp receiver fails" 1 "$CHECK" "$SCRATCH/no-snmp"
expect_output "the missing snmp entry names the receiver" "snmpreceiver"

for edge in builder-edge.yaml builder-edge-static.yaml; do
  scratch_tree "$SCRATCH/no-netflow-$edge"
  grep -v "netflowreceiver =>" "$ROOT/$edge" >"$SCRATCH/no-netflow-$edge/$edge"
  expect_exit_code "$edge without the patched netflow replace fails" 1 "$CHECK" "$SCRATCH/no-netflow-$edge"
  expect_output "the missing netflow replace names $edge" "$edge does not replace .*netflowreceiver"
done

for module in netflowreceiver awss3receiver awslogsencodingextension googlecloudlogentryencodingextension flowlogexporter logshapeprocessor sourcetagprocessor; do
  scratch_tree "$SCRATCH/gateway-no-$module-replace"
  grep -v "$module =>" "$ROOT/builder-gateway.yaml" >"$SCRATCH/gateway-no-$module-replace/builder-gateway.yaml"
  expect_exit_code "the gateway manifest without the $module replace fails" 1 "$CHECK" "$SCRATCH/gateway-no-$module-replace"
  expect_output "the missing gateway replace names $module" "builder-gateway.yaml does not replace .*$module"

  scratch_tree "$SCRATCH/gateway-no-$module-entry"
  grep -v "gomod: .*$module" "$ROOT/builder-gateway.yaml" >"$SCRATCH/gateway-no-$module-entry/builder-gateway.yaml"
  expect_exit_code "the gateway manifest without the $module entry fails" 1 "$CHECK" "$SCRATCH/gateway-no-$module-entry"
  expect_output "the missing gateway entry names $module" "builder-gateway.yaml does not list .*$module"
done

scratch_tree "$SCRATCH/gone"
rm -rf "$SCRATCH/gone/receiver/googlecloudmonitoringreceiver"
expect_exit_code "a replace to a missing directory fails" 1 "$CHECK" "$SCRATCH/gone"
expect_output "the missing directory has no go.mod" "has no go.mod"

scratch_tree "$SCRATCH/renamed"
sed -i.bak 's#^module .*#module example.com/other#' "$SCRATCH/renamed/receiver/googlecloudmonitoringreceiver/go.mod"
expect_exit_code "a module of another name fails" 1 "$CHECK" "$SCRATCH/renamed"
expect_output "the other name is shown" "example.com/other"

# Every manifest builds with cmd/otelcol-custom, so each must replace each local module that main imports.
for manifest in builder-edge builder-edge-static builder-edge-windows builder-edge-freebsd builder-edge-darwin builder-gateway builder-scrape; do
  scratch_tree "$SCRATCH/no-rv-$manifest"
  grep -v "processor/resourceversionprocessor =>" "$ROOT/$manifest.yaml" >"$SCRATCH/no-rv-$manifest/$manifest.yaml"
  expect_exit_code "$manifest.yaml without the resourceversionprocessor replace fails" 1 "$CHECK" "$SCRATCH/no-rv-$manifest"
  expect_output "the missing replace names the manifest and the module" "$manifest.yaml does not replace .*resourceversionprocessor, which cmd/otelcol-custom imports"
done

scratch_tree "$SCRATCH/new-import"
sed -i.bak 's#^import (#import (\n\t_ "github.com/vladistan/otelcol-custom/processor/newlocalprocessor"#' "$SCRATCH/new-import/cmd/otelcol-custom/main.go"
expect_exit_code "a new local import in main fails every manifest that lacks its replace" 1 "$CHECK" "$SCRATCH/new-import"
expect_output "the new import is named" "newlocalprocessor, which cmd/otelcol-custom imports"
expect_output "the count of manifests is shown" "7 manifest"

scratch_tree "$SCRATCH/import-in-test-only"
printf 'package main\n\nimport _ "github.com/vladistan/otelcol-custom/processor/testonlyprocessor"\n' >"$SCRATCH/import-in-test-only/cmd/otelcol-custom/x_test.go"
expect_exit_code "an import that only a test file uses is not required" 0 "$CHECK" "$SCRATCH/import-in-test-only"

scratch_tree "$SCRATCH/no-cmd"
rm -rf "$SCRATCH/no-cmd/cmd"
expect_exit_code "a tree without cmd/otelcol-custom skips the import check" 0 "$CHECK" "$SCRATCH/no-cmd"

scratch_tree "$SCRATCH/empty"
rm -f "$SCRATCH/empty"/builder-*.yaml
expect_exit_code "a directory with no manifests is a usage error" 2 "$CHECK" "$SCRATCH/empty"
expect_output "usage error says no manifests" "no builder-"

expect_exit_code "a missing directory is a usage error" 2 "$CHECK" "$SCRATCH/absent"
expect_output "usage error names the directory" "absent"

[ "$failures" -eq 0 ]
