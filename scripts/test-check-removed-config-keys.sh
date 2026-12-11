#!/usr/bin/env bash
# Tests check-removed-config-keys.sh against scratch configs. No network.
# Usage: test-check-removed-config-keys.sh
# Exit: 0 all pass, 1 a case failed.
set -euo pipefail
unset CDPATH

ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)"
readonly ROOT
readonly CHECK="$ROOT/scripts/check-removed-config-keys.sh"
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

write() {
  mkdir -p "$(dirname -- "$1")"
  cat >"$1"
}

write "$SCRATCH/clean/ok.yaml" <<'EOF'
processors:
  transform:
    log_statements:
      - context: log
        flatten:
          log: true
exporters:
  debug:
service:
  pipelines:
    logs:
      exporters: [debug]
EOF
expect_exit_code "a config with no removed key passes" 0 "$CHECK" "$SCRATCH/clean"
expect_output "success output counts the files" "no removed key: 1 file"

write "$SCRATCH/flat/a.yaml" <<'EOF'
processors:
  transform:
    flatten_data: true
EOF
expect_exit_code "transform flatten_data fails" 1 "$CHECK" "$SCRATCH/flat"
expect_output "the file, line and key are named" "a.yaml:3: removed key flatten_data"
expect_output "the replacement is named" "flatten.log"

write "$SCRATCH/es/a.yaml" <<'EOF'
exporters:
  elasticsearch/main:
    endpoints: [http://localhost:9200]
    mapping:
      mode: ecs
EOF
expect_exit_code "elasticsearch mapping mode fails" 1 "$CHECK" "$SCRATCH/es"
expect_output "the mapping mode path is named" "a.yaml:5: removed key elasticsearch mapping::mode"

write "$SCRATCH/es2/a.yaml" <<'EOF'
exporters:
  elasticsearch:
    retry:
      enabled: true
      max_requests: 4
EOF
expect_exit_code "elasticsearch retry max_requests fails" 1 "$CHECK" "$SCRATCH/es2"
expect_output "the retry key path is named" "a.yaml:5: removed key elasticsearch retry::max_requests"

write "$SCRATCH/es3/a.yaml" <<'EOF'
exporters:
  elasticsearch:
    logs_dynamic_index:
      enabled: true
    metrics_dynamic_index:
      enabled: true
EOF
expect_exit_code "the dynamic index keys fail" 1 "$CHECK" "$SCRATCH/es3"
expect_output "the first dynamic index key is named" "a.yaml:3: removed key logs_dynamic_index"
expect_output "the second dynamic index key is named" "a.yaml:5: removed key metrics_dynamic_index"

write "$SCRATCH/gate/launch.sh" <<'EOF'
exec otelcol-edge --feature-gates=filelog.protobufCheckpointEncoding --config x.yaml
EOF
expect_exit_code "the filelog gate fails in any file" 1 "$CHECK" "$SCRATCH/gate"
expect_output "the gate is named" "removed key filelog.protobufCheckpointEncoding"

write "$SCRATCH/lag/a.yaml" <<'EOF2'
receivers:
  awscloudwatch:
    region: us-east-1
    logs:
      poll_interval: 1m
      settle_lag: 30s
EOF2
expect_exit_code "the awscloudwatch settle_lag key fails" 1 "$CHECK" "$SCRATCH/lag"
expect_output "the settle_lag key is named with its replacement" "a.yaml:6: removed key settle_lag (use logs.delay)"

write "$SCRATCH/delay/a.yaml" <<'EOF2'
receivers:
  awscloudwatch:
    region: us-east-1
    logs:
      delay: 30s
EOF2
expect_exit_code "the awscloudwatch delay key passes" 0 "$CHECK" "$SCRATCH/delay"

# The same words under other components are not the removed keys.
write "$SCRATCH/other/a.yaml" <<'EOF'
exporters:
  otlp:
    retry_on_failure:
      max_elapsed_time: 30s
  somethingelse:
    mapping:
      mode: fast
    retry:
      max_requests: 2
EOF
expect_exit_code "mapping mode and max_requests outside elasticsearch pass" 0 "$CHECK" "$SCRATCH/other"

write "$SCRATCH/mixed/a.yaml" <<'EOF'
exporters:
  elasticsearch:
    mapping:
      other: x
    retry:
      enabled: true
EOF
expect_exit_code "elasticsearch keys that were not removed pass" 0 "$CHECK" "$SCRATCH/mixed"

write "$SCRATCH/two/a.yaml" <<'EOF'
processors:
  transform:
    flatten_data: true
EOF
write "$SCRATCH/two/sub/b.yaml" <<'EOF'
exporters:
  elasticsearch:
    traces_dynamic_index:
      enabled: true
EOF
expect_exit_code "a directory is searched recursively" 1 "$CHECK" "$SCRATCH/two"
expect_output "the nested file is named" "b.yaml:3: removed key traces_dynamic_index"
expect_output "both files are counted in the failure" "2 removed key"

expect_exit_code "a single file can be named" 1 "$CHECK" "$SCRATCH/two/a.yaml"

expect_exit_code "a missing path is a usage error" 2 "$CHECK" "$SCRATCH/nope"
expect_output "the missing path is named" "does not exist"
mkdir "$SCRATCH/empty"
expect_exit_code "a directory with no file is an error" 2 "$CHECK" "$SCRATCH/empty"
expect_output "the empty directory message" "no files under"
expect_exit_code "an unknown option is a usage error" 2 "$CHECK" --bogus
expect_output "the unknown option is named" "unknown option --bogus"

# The shipped configs and the deploy files carry none of the keys.
expect_exit_code "the shipped configs and deploy files hold no removed key" 0 "$CHECK"
expect_output "the default run names test/configs" "no removed key"

[ "$failures" -eq 0 ]
