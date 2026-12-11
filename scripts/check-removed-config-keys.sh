#!/usr/bin/env bash
# Fails when a shipped config or deploy file still uses a key that collector
# v0.166.0 removed: `flatten_data` of the `transform` processor (it is
# `flatten.log` now), the `elasticsearch` keys `mapping::mode`,
# `retry::max_requests` and `*_dynamic_index`, the feature gate
# `filelog.protobufCheckpointEncoding`, and the `awscloudwatch` key `settle_lag`
# (now `logs.delay`).
# `mapping` and `retry` only count under an `elasticsearch` exporter.
#
# Usage: check-removed-config-keys.sh [PATH...]
#   PATH  a file, or a directory searched recursively; default: test/configs
#         and deploy
# Exit: 0 no removed key, 1 a removed key found, 2 usage error.
set -euo pipefail
unset CDPATH

readonly PROGRAM="${0##*/}"
ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)" || {
  echo "$PROGRAM: cannot resolve the script directory" >&2
  exit 2
}
readonly ROOT

die() {
  echo "$PROGRAM: $*" >&2
  exit 2
}

paths=()
while [ $# -gt 0 ]; do
  case "$1" in
  -*) die "unknown option $1" ;;
  *) paths+=("$1") ;;
  esac
  shift
done
[ ${#paths[@]} -gt 0 ] || paths=("$ROOT/test/configs" "$ROOT/deploy")

files=()
for path in "${paths[@]}"; do
  if [ -f "$path" ]; then
    files+=("$path")
  elif [ -d "$path" ]; then
    while IFS= read -r file; do
      files+=("$file")
    done < <(find "$path" -type f | LC_ALL=C sort)
  else
    die "$path does not exist"
  fi
done
[ ${#files[@]} -gt 0 ] || die "no files under ${paths[*]}"

# One awk pass per file. A YAML key line sets its name at its indent and drops
# every deeper name, so the names above a line are its path.
readonly SEARCH='
function report(key, hint) {
	printf "%s:%d: removed key %s (%s)\n", FILENAME, FNR, key, hint
	found++
}
function under_elasticsearch(indent,    i) {
	for (i = 0; i < indent; i++) if (name[i] ~ /^elasticsearch/) return 1
	return 0
}
/protobufCheckpointEncoding/ { report("filelog.protobufCheckpointEncoding", "the gate is gone"); next }
/mapping::mode/ { report("elasticsearch mapping::mode", "removed"); next }
/retry::max_requests/ { report("elasticsearch retry::max_requests", "removed"); next }
match($0, /^[ \t]*(- +)?[A-Za-z0-9_.\/-]+[ \t]*:/) {
	line = $0
	sub(/^[ \t]*(- +)?/, "", line)
	key = line
	sub(/[ \t]*:.*/, "", key)
	match($0, /^[ \t]*(- +)?/)
	indent = RLENGTH
	for (i = indent; i < 64; i++) delete name[i]
	name[indent] = key
	parent = ""
	for (i = indent - 1; i >= 0; i--) if (i in name) { parent = name[i]; break }
	if (key == "flatten_data") report("flatten_data", "use flatten.log")
	else if (key == "settle_lag") report("settle_lag", "use logs.delay")
	else if (key ~ /_dynamic_index$/) report(key, "removed with the elasticsearch rework")
	else if (key == "mode" && parent == "mapping" && under_elasticsearch(indent)) report("elasticsearch mapping::mode", "removed")
	else if (key == "max_requests" && parent == "retry" && under_elasticsearch(indent)) report("elasticsearch retry::max_requests", "removed")
}
END { exit(found > 0) }
'

WORK_DIR="$(mktemp -d)" || die "cannot create a scratch directory"
readonly WORK_DIR
trap 'rm -rf "$WORK_DIR"' EXIT

status=0
total=0
for file in "${files[@]}"; do
  awk "$SEARCH" "$file" >"$WORK_DIR/hits" || true
  if [ -s "$WORK_DIR/hits" ]; then
    cat "$WORK_DIR/hits"
    total=$((total + $(wc -l <"$WORK_DIR/hits")))
    status=1
  fi
done

if [ "$status" -ne 0 ]; then
  echo "$total removed key(s) in ${#files[@]} file(s)"
  exit 1
fi
echo "no removed key: ${#files[@]} file(s) searched"
