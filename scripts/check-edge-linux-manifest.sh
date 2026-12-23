#!/usr/bin/env bash
# Fails unless builder-edge.yaml and builder-edge-static.yaml list the journald processor under "processors:"
# and the ipsec, tcpstate and ipmi receivers under "receivers:", each with its replace, so neither Linux edge image
# drops them, and pin go-ipmi to v0.9.2 (the scrape manifest pins the same version).
# The macoslogstreamreceiver is intentionally absent from both: it reads the macOS unified log.
# Neither manifest may list it or the macOS-only macmempressure, macboot, heartbeat or macthermal receiver, in a gomod or a replace line.
# builder-gateway.yaml and builder-scrape.yaml may list none of ipsecreceiver,
# tcpstatereceiver, macmempressurereceiver, macbootreceiver, heartbeatreceiver, macthermalreceiver and macoslogstreamreceiver.
# builder-gateway.yaml may not list ipmireceiver either; builder-scrape.yaml lists it.
# A replace line looks like:
#   - github.com/x/y => ../../processor/y
#
# Usage: check-edge-linux-manifest.sh [DIR]   (DIR holds the five manifests)
# Exit: 0 PASS, 1 a manifest lacks the entry or the replace, 2 usage error or unreadable input.
set -euo pipefail
unset CDPATH

readonly PROGRAM="${0##*/}"
readonly PROCESSOR="github.com/vladistan/otelcol-custom/processor/journaldprocessor"
readonly IPSEC="github.com/vladistan/otelcol-custom/receiver/ipsecreceiver"
readonly TCPSTATE="github.com/vladistan/otelcol-custom/receiver/tcpstatereceiver"
readonly IPMI="github.com/vladistan/otelcol-custom/receiver/ipmireceiver"
readonly GO_IPMI_PIN='^[[:space:]]*-[[:space:]]+github\.com/bougou/go-ipmi[[:space:]]+=>[[:space:]]+github\.com/bougou/go-ipmi[[:space:]]+v0\.9\.2[[:space:]]*$'
readonly MAC_ONLY=(macmempressurereceiver macbootreceiver heartbeatreceiver macthermalreceiver macoslogstreamreceiver)
readonly MANIFESTS=(builder-edge.yaml builder-edge-static.yaml)
readonly OTHERS=(builder-gateway.yaml builder-scrape.yaml)
readonly EDGE_ONLY=(ipsecreceiver tcpstatereceiver "${MAC_ONLY[@]}")

die() {
  echo "$PROGRAM: $*" >&2
  exit 2
}

[ $# -le 1 ] || die "usage: $PROGRAM [DIR]"
if [ $# -eq 1 ]; then
  dir="$1"
else
  dir="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)" || die "cannot resolve the script directory"
fi
[ -d "$dir" ] || die "$dir is not a directory"

failed=0
for name in "${MANIFESTS[@]}"; do
  manifest="$dir/$name"
  [ -r "$manifest" ] || die "cannot read $manifest"
  missing=()
  for spec in "processors:$PROCESSOR:processors" "receivers:$IPSEC:receivers" "receivers:$TCPSTATE:receivers" "receivers:$IPMI:receivers"; do
    section="${spec%%:*}"
    rest="${spec#*:}"
    module="${rest%:*}"
    label="${rest##*:}"
    if ! sed -n "/^${section}:/,/^[a-z_]*:/p" "$manifest" |
      grep -E -- "^[[:space:]]*-[[:space:]]+gomod:[[:space:]]+${module//./\\.}[[:space:]]" >/dev/null; then
      missing+=("the $label entry for $module")
    fi
    if ! grep -Eq -- "^[[:space:]]*-[[:space:]]+${module//./\\.}[[:space:]]+=>[[:space:]]+\.\./\.\./" "$manifest"; then
      missing+=("the replace of $module")
    fi
  done
  if ! grep -Eq -- "$GO_IPMI_PIN" "$manifest"; then
    missing+=("the go-ipmi v0.9.2 pin")
  fi
  for mac_only in "${MAC_ONLY[@]}"; do
    if grep -v '^[[:space:]]*#' "$manifest" | grep -q -- "$mac_only"; then
      missing+=("nothing of the macOS-only $mac_only, but it is listed")
    fi
  done
  if [ "${#missing[@]}" -eq 0 ]; then
    echo "PASS: $name lists journaldprocessor, ipsecreceiver, tcpstatereceiver and ipmireceiver and replaces them"
  else
    for item in "${missing[@]}"; do
      echo "FAIL: $name lacks $item"
    done
    failed=1
  fi
done

for name in "${OTHERS[@]}"; do
  manifest="$dir/$name"
  [ -r "$manifest" ] || die "cannot read $manifest"
  listed=0
  bans=("${EDGE_ONLY[@]}")
  [ "$name" != builder-gateway.yaml ] || bans+=(ipmireceiver)
  for edge_only in "${bans[@]}"; do
    if grep -v '^[[:space:]]*#' "$manifest" | grep -q -- "$edge_only"; then
      echo "FAIL: $name lists the edge-only $edge_only"
      listed=1
      failed=1
    fi
  done
  [ "$listed" -ne 0 ] || echo "PASS: $name lists none of ${bans[*]}"
done

if [ "$failed" -ne 0 ]; then
  exit 1
fi
echo "PASS: ${#MANIFESTS[@]} Linux edge manifests build journaldprocessor, ipsecreceiver, tcpstatereceiver and ipmireceiver"
