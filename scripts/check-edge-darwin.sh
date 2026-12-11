#!/usr/bin/env bash
# Checks a macOS edge binary: darwin/amd64, CGO on, stamped with the version.
# Its `components` output must list the macOS parts and no Linux-only receiver.
# Nothing is installed or loaded; `components` starts no service.
#
# Usage: check-edge-darwin.sh BINARY VERSION
# Exit: 0 PASS, 1 a check failed, 2 usage error.
set -euo pipefail
unset CDPATH

readonly PROGRAM="${0##*/}"
ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)"
readonly ROOT
[ $# -eq 2 ] || {
  echo "usage: $PROGRAM BINARY VERSION" >&2
  exit 2
}
bin="$1"
version="$2"
[ -f "$bin" ] || {
  echo "FAIL: missing binary: $bin" >&2
  exit 1
}

info="$(go version -m "$bin")"
for want in GOOS=darwin GOARCH=amd64 CGO_ENABLED=1; do
  printf '%s\n' "$info" | grep -Eq "build[[:space:]]+${want}\$" || {
    echo "FAIL: $bin lacks build setting $want" >&2
    exit 1
  }
done
"$ROOT/scripts/check-release-stamp.sh" "$bin" "$version"

components="$(OTELCOL_CUSTOM_DISABLE_TELEMETRY=1 "$bin" components)"
for want in file_log host_metrics macos_log_stream macmempressure macboot heartbeat tcpstate macthermal resource_detection logshape sourcetag otlp_http file_storage health_check; do
  printf '%s\n' "$components" | grep -Eq "name: $want\$" || {
    echo "FAIL: components lacks $want" >&2
    exit 1
  }
done
for gone in psi ethtool smart hwmon ksm zfskstat ipmi iscsi megaraid pve gpu journald macos_unified_logging; do
  if printf '%s\n' "$components" | grep -Eq "name: $gone\$"; then
    echo "FAIL: components lists $gone, which the macOS edge leaves out" >&2
    exit 1
  fi
done
echo "PASS: $bin is a darwin/amd64 build, CGO on, version $version, with the macOS components only"
