#!/usr/bin/env bash
# Guards builder-edge-windows.yaml: its components may differ from
# builder-edge-static.yaml only by the REMOVED and ADDED lists below. Extend
# ADDED when a component is added to the Windows edge (winlogprocessor,
# windowhistprocessor, gpureceiver, fswatchreceiver, windowseventlogcapreceiver, windiskhealthreceiver, sqlserverreceiver, tightvncprocessor). Extend REMOVED when a Linux-only
# component joins the static edge (journald, journald processor, psi, containername, kthread, processlifetime, openvpnstatus,
# docker_stats, k8sattributes, ethtool, pve, zfskstat, k8s_observer, receiver_creator, the six
# application receivers, hwmon, iscsi, smart). The decoder and schema modules smartdecode and hwschema are shared with
# windiskhealthreceiver and stay in both manifests.
# The tcpstatereceiver is intentionally absent from the Windows edge: it reads /proc or the macOS kernel list, and its REMOVED entries record that.
# The macoslogstreamreceiver is intentionally absent from the Windows edge: it reads the macOS unified log.
# The macOS-only macmempressurereceiver, macbootreceiver, heartbeatreceiver and macthermalreceiver are in neither list: listing it here fails as an unexpected addition.
# Components are the "gomod:" module paths and the "replace:" left sides.
#
# Usage: check-edge-windows-manifest.sh [WINDOWS_MANIFEST [STATIC_MANIFEST]]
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
readonly REMOVED=(
  "$CONTRIB/receiver/journaldreceiver"
  "$LOCAL/processor/journaldprocessor"
  "replace:$LOCAL/processor/journaldprocessor"
  "$CONTRIB/receiver/prometheusreceiver"
  "$CONTRIB/receiver/dockerstatsreceiver"
  "$CONTRIB/receiver/snmpreceiver"
  "$CONTRIB/receiver/netflowreceiver"
  "replace:$CONTRIB/receiver/netflowreceiver"
  "$CONTRIB/processor/k8sattributesprocessor"
  "$CONTRIB/extension/observer/k8sobserver"
  "$CONTRIB/receiver/receivercreator"
  "$CONTRIB/receiver/redisreceiver"
  "$CONTRIB/receiver/postgresqlreceiver"
  "$CONTRIB/receiver/mysqlreceiver"
  "$CONTRIB/receiver/mongodbreceiver"
  "$CONTRIB/receiver/rabbitmqreceiver"
  "$CONTRIB/receiver/nginxreceiver"
  "$LOCAL/receiver/psireceiver"
  "replace:$LOCAL/receiver/psireceiver"
  "$LOCAL/receiver/ethtoolreceiver"
  "replace:$LOCAL/receiver/ethtoolreceiver"
  "$LOCAL/receiver/pvereceiver"
  "replace:$LOCAL/receiver/pvereceiver"
  "$LOCAL/processor/containernameprocessor"
  "replace:$LOCAL/processor/containernameprocessor"
  "$LOCAL/receiver/openvpnstatusreceiver"
  "replace:$LOCAL/receiver/openvpnstatusreceiver"
  "$LOCAL/processor/kthreadprocessor"
  "replace:$LOCAL/processor/kthreadprocessor"
  "$LOCAL/processor/processlifetimeprocessor"
  "replace:$LOCAL/processor/processlifetimeprocessor"
  "$LOCAL/receiver/zfskstatreceiver"
  "replace:$LOCAL/receiver/zfskstatreceiver"
  "$LOCAL/receiver/hwmonreceiver"
  "replace:$LOCAL/receiver/hwmonreceiver"
  "$LOCAL/receiver/iscsireceiver"
  "replace:$LOCAL/receiver/iscsireceiver"
  "$LOCAL/receiver/smartreceiver"
  "replace:$LOCAL/receiver/smartreceiver"
  "$LOCAL/receiver/idracreceiver"
  "replace:$LOCAL/receiver/idracreceiver"
  "$LOCAL/receiver/megaraidreceiver"
  "replace:$LOCAL/receiver/megaraidreceiver"
  "$LOCAL/receiver/ipmireceiver"
  "replace:$LOCAL/receiver/ipmireceiver"
  "replace:github.com/bougou/go-ipmi"
  "$LOCAL/receiver/ksmreceiver"
  "replace:$LOCAL/receiver/ksmreceiver"
  "$LOCAL/receiver/ipsecreceiver"
  "replace:$LOCAL/receiver/ipsecreceiver"
  "$LOCAL/receiver/tcpstatereceiver"
  "replace:$LOCAL/receiver/tcpstatereceiver"
)
readonly ADDED=(
  "$CONTRIB/receiver/windowsperfcountersreceiver"
  "$CONTRIB/receiver/sqlserverreceiver"
  "go.opentelemetry.io/collector/confmap/provider/envprovider"
  "go.opentelemetry.io/collector/confmap/provider/fileprovider"
  "go.opentelemetry.io/collector/confmap/provider/httpprovider"
  "go.opentelemetry.io/collector/confmap/provider/httpsprovider"
  "go.opentelemetry.io/collector/confmap/provider/yamlprovider"
  "$LOCAL/processor/winlogprocessor"
  "replace:$LOCAL/processor/winlogprocessor"
  "$LOCAL/receiver/gpureceiver"
  "replace:$LOCAL/receiver/gpureceiver"
  "$LOCAL/processor/tightvncprocessor"
  "replace:$LOCAL/processor/tightvncprocessor"
  "$LOCAL/receiver/fswatchreceiver"
  "replace:$LOCAL/receiver/fswatchreceiver"
  "$LOCAL/receiver/windowseventlogcapreceiver"
  "replace:$LOCAL/receiver/windowseventlogcapreceiver"
  "$LOCAL/receiver/windiskhealthreceiver"
  "replace:$LOCAL/receiver/windiskhealthreceiver"
  "replace:$CONTRIB/pkg/stanza"
)

die() {
  echo "$PROGRAM: $*" >&2
  exit 2
}

list_components() {
  sed -nE \
    -e 's/^[[:space:]]*-[[:space:]]+gomod:[[:space:]]+([^[:space:]]+).*/\1/p' \
    -e 's/^[[:space:]]*-[[:space:]]+([^[:space:]]+)[[:space:]]+=>.*/replace:\1/p' "$1" |
    LC_ALL=C sort -u
}

sort_lines() {
  printf '%s\n' "$@" | LC_ALL=C sort -u
}

windows_manifest="${1:-$ROOT/builder-edge-windows.yaml}"
static_manifest="${2:-$ROOT/builder-edge-static.yaml}"
[ $# -le 2 ] || die "usage: $PROGRAM [WINDOWS_MANIFEST [STATIC_MANIFEST]]"
[ -f "$windows_manifest" ] || die "$windows_manifest does not exist"
[ -f "$static_manifest" ] || die "$static_manifest does not exist"

windows_components="$(list_components "$windows_manifest")" || die "cannot read $windows_manifest"
static_components="$(list_components "$static_manifest")" || die "cannot read $static_manifest"
removed_components="$(comm -13 <(printf '%s\n' "$windows_components") <(printf '%s\n' "$static_components"))"
added_components="$(comm -13 <(printf '%s\n' "$static_components") <(printf '%s\n' "$windows_components"))"

status=0
report() {
  local label="$1" actual="$2" allowed="$3" line
  while IFS= read -r line; do
    [ -n "$line" ] || continue
    echo "FAIL: unexpected $label: $line"
    status=1
  done < <(comm -23 <(printf '%s\n' "$actual") <(printf '%s\n' "$allowed"))
  while IFS= read -r line; do
    [ -n "$line" ] || continue
    echo "FAIL: expected $label is missing: $line"
    status=1
  done < <(comm -13 <(printf '%s\n' "$actual") <(printf '%s\n' "$allowed"))
}
report "removal" "$removed_components" "$(sort_lines "${REMOVED[@]}")"
report "addition" "$added_components" "$(sort_lines "${ADDED[@]}")"

# The providers section must name every provider the entrypoint imports: an explicit section replaces the
# builder default, and a provider left out loses its pinned version in the generated go.mod.
main_go="$ROOT/cmd/otelcol-custom/main.go"
[ -f "$main_go" ] || die "$main_go does not exist"
wanted_providers="$(sed -nE 's#^[[:space:]]*([a-z]+[[:space:]]+)?"go\.opentelemetry\.io/collector/confmap/provider/([a-z]+provider)".*#\2#p' "$main_go" | LC_ALL=C sort -u)"
listed_providers="$(awk '/^providers:/ {f = 1; next} /^[a-z]/ {f = 0} f' "$windows_manifest" | sed -nE 's#.*confmap/provider/([a-z]+provider)[[:space:]].*#\1#p' | LC_ALL=C sort -u)"
[ -n "$wanted_providers" ] || die "no config provider imports found in $main_go"
while IFS= read -r provider; do
  [ -n "$provider" ] || continue
  echo "FAIL: provider $provider is imported by the entrypoint and missing from providers:"
  status=1
done < <(comm -23 <(printf '%s\n' "$wanted_providers") <(printf '%s\n' "$listed_providers"))
while IFS= read -r provider; do
  [ -n "$provider" ] || continue
  echo "FAIL: provider $provider is listed in providers: and not imported by the entrypoint"
  status=1
done < <(comm -13 <(printf '%s\n' "$wanted_providers") <(printf '%s\n' "$listed_providers"))

[ "$status" -eq 0 ] && echo "PASS: edge-windows differs from edge-static only by the allowed list"
exit "$status"
