#!/usr/bin/env bash
# Fails unless every OCB run in the build recipes is preceded by a delete of the
# top-level *.go files of that manifest's build directory.
# Usage: check-ocb-clean.sh [ROOT]   (ROOT holds justfile and just/*.just; default: the module root)
# Exit: 0 all deletes present, 1 a recipe lacks its delete.
set -euo pipefail
unset CDPATH

ROOT="${1:-$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)}"
readonly ROOT

# dirs_for CONFIG : the build directory spellings the recipes use for a manifest.
dirs_for() {
  case "$1" in
    builder-edge-windows.yaml) echo 'build/edge-windows {{edge_windows_dir}}' ;;
    builder-edge-darwin.yaml) echo 'build/edge-darwin {{edge_darwin_dir}}' ;;
    builder-edge-freebsd.yaml) echo 'build/edge-freebsd {{edge_freebsd_dir}}' ;;
    '{{validate_freebsd_dir}}.yaml') echo 'build/validate-freebsd {{validate_freebsd_dir}}' ;;
    builder-*.yaml)
      local name="${1#builder-}"
      echo "build/${name%.yaml}"
      ;;
    *) echo "" ;;
  esac
}

status=0
for f in "$ROOT/justfile" "$ROOT"/just/*.just; do
  [ -f "$f" ] || continue
  prev=""
  n=0
  while IFS= read -r line; do
    n=$((n + 1))
    if [[ "$line" == *'cmd/builder@v{{ocb_version}} --config '* ]]; then
      config="${line#*--config }"
      config="${config%% *}"
      dirs="$(dirs_for "$config")"
      ok=0
      for d in $dirs; do
        if [[ "$prev" == *"find $d -maxdepth 1 -name '*.go' -delete"* ]]; then ok=1; fi
      done
      if [ "$ok" -eq 0 ]; then
        echo "FAIL: ${f#"$ROOT"/}:$n runs OCB for $config with no delete of ${dirs:-its build directory} just before it" >&2
        status=1
      fi
    fi
    prev="$line"
  done <"$f"
done
[ "$status" -eq 0 ] && echo "OK: every OCB run is preceded by a stale *.go delete"
exit "$status"
