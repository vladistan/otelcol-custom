#!/usr/bin/env bash
# Guards builder-edge-darwin.yaml: its "gomod:" components are exactly EXPECTED.
# No other line may name a Linux-only component.
# A new component fails until someone adds it to EXPECTED.
#
# Usage: check-edge-darwin-manifest.sh [DARWIN_MANIFEST]
# Exit: 0 PASS, 1 unexpected difference, 2 usage error or a failed command.
set -euo pipefail
unset CDPATH

readonly PROGRAM="${0##*/}"
ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)" || {
  echo "$PROGRAM: cannot resolve the script directory" >&2
  exit 2
}
readonly ROOT
readonly CONTRIB="github.com/open-telemetry/opentelemetry-collector-contrib"
readonly LOCAL="github.com/vladistan/otelcol-custom"
readonly EXPECTED=(
  "$CONTRIB/extension/healthcheckextension"
  "$CONTRIB/extension/storage/filestorage"
  "$CONTRIB/receiver/filelogreceiver"
  "$CONTRIB/receiver/hostmetricsreceiver"
  "$LOCAL/receiver/macoslogstreamreceiver"
  "$LOCAL/receiver/macmempressurereceiver"
  "$LOCAL/receiver/macbootreceiver"
  "$LOCAL/receiver/heartbeatreceiver"
  "$LOCAL/receiver/tcpstatereceiver"
  "$LOCAL/receiver/macthermalreceiver"
  "go.opentelemetry.io/collector/processor/batchprocessor"
  "go.opentelemetry.io/collector/processor/memorylimiterprocessor"
  "$CONTRIB/processor/resourcedetectionprocessor"
  "$CONTRIB/processor/resourceprocessor"
  "$CONTRIB/processor/transformprocessor"
  "$CONTRIB/processor/filterprocessor"
  "$CONTRIB/processor/attributesprocessor"
  "$LOCAL/processor/normalizedloadprocessor"
  "$LOCAL/processor/resourceversionprocessor"
  "$LOCAL/processor/logrecombineprocessor"
  "$LOCAL/processor/logshapeprocessor"
  "$LOCAL/processor/sourcetagprocessor"
  "go.opentelemetry.io/collector/exporter/otlpexporter"
  "go.opentelemetry.io/collector/exporter/otlphttpexporter"
)
# Linux-only receivers; each is named by its module directory.
readonly FORBIDDEN=(psireceiver ethtoolreceiver smartreceiver hwmonreceiver ksmreceiver zfskstatreceiver ipsecreceiver
  ipmireceiver iscsireceiver megaraidreceiver pvereceiver gpureceiver journaldreceiver)

die() {
  echo "$PROGRAM: $*" >&2
  exit 2
}

manifest="${1:-$ROOT/builder-edge-darwin.yaml}"
[ $# -le 1 ] || die "usage: $PROGRAM [DARWIN_MANIFEST]"
[ -f "$manifest" ] || die "$manifest does not exist"

actual="$(sed -nE 's/^[[:space:]]*-[[:space:]]+gomod:[[:space:]]+([^[:space:]]+)[[:space:]]+v.*/\1/p' "$manifest" | LC_ALL=C sort -u)" ||
  die "cannot read $manifest"
expected="$(printf '%s\n' "${EXPECTED[@]}" | LC_ALL=C sort -u)"

status=0
while IFS= read -r line; do
  [ -n "$line" ] || continue
  echo "FAIL: unexpected component: $line"
  status=1
done < <(comm -23 <(printf '%s\n' "$actual") <(printf '%s\n' "$expected"))
while IFS= read -r line; do
  [ -n "$line" ] || continue
  echo "FAIL: expected component is missing: $line"
  status=1
done < <(comm -13 <(printf '%s\n' "$actual") <(printf '%s\n' "$expected"))

code="$(grep -v '^[[:space:]]*#' "$manifest" || true)"
for name in "${FORBIDDEN[@]}"; do
  if printf '%s\n' "$code" | grep -q -- "$name"; then
    echo "FAIL: Linux-only component in the macOS manifest: $name"
    status=1
  fi
done

[ "$status" -eq 0 ] && echo "PASS: edge-darwin lists exactly the macOS components"
exit "$status"
