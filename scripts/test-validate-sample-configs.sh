#!/usr/bin/env bash
# Tests validate-sample-configs.sh with a stub docker. No network, no collector.
# Usage: test-validate-sample-configs.sh
# Exit: 0 all pass, 1 a case failed.
set -euo pipefail
unset CDPATH

ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)"
readonly ROOT
readonly VALIDATE="$ROOT/scripts/validate-sample-configs.sh"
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

# expect_no_output NAME PATTERN : the last command output does not contain PATTERN.
expect_no_output() {
  if grep -q -- "$2" "$SCRATCH/out"; then
    echo "FAIL: $1 (found $2)"
    sed 's/^/    /' "$SCRATCH/out"
    failures=$((failures + 1))
  else
    echo "PASS: $1"
  fi
}

mkdir -p "$SCRATCH/configs" "$SCRATCH/bin"
for name in edge-a gateway-b scrape-c local-edge local-gateway gpu-edge gpu-gateway k8s-cluster; do
  printf 'receivers:\n  nop:\n' >"$SCRATCH/configs/$name.yaml"
done
for name in windows-edge macos-edge truenas-core-edge; do
  printf 'receivers:\n  nop:\n' >"$SCRATCH/configs/$name.yaml"
done
printf 'apiVersion: v1\nkind: Secret\nmetadata:\n  name: x\n' >"$SCRATCH/configs/scrape-d-deployment.yaml"
for bin in edge gateway scrape; do
  printf '#!/bin/sh\nexit 0\n' >"$SCRATCH/bin/$bin"
  chmod +x "$SCRATCH/bin/$bin"
done
bins=(--edge "$SCRATCH/bin/edge" --gateway "$SCRATCH/bin/gateway" --scrape "$SCRATCH/bin/scrape")

# The plan: which binary reads which config, and what is not run.
expect_exit_code "the dry run lists the plan" 0 "$VALIDATE" --dry-run "${bins[@]}" "$SCRATCH/configs"/*.yaml
expect_output "an edge config runs on the edge binary" "PLAN edge-a.yaml edge"
expect_output "a gateway config runs on the gateway binary" "PLAN gateway-b.yaml gateway"
expect_output "a scrape config runs on the scrape binary" "PLAN scrape-c.yaml scrape"
expect_output "local-edge runs on the edge binary" "PLAN local-edge.yaml edge"
expect_output "local-gateway runs on the gateway binary" "PLAN local-gateway.yaml gateway"
expect_output "gpu-gateway runs on the gateway binary" "PLAN gpu-gateway.yaml gateway"
expect_output "the cluster config runs on the gateway binary" "PLAN k8s-cluster.yaml gateway"
expect_output "a Windows config is skipped with its reason" "SKIP windows-edge.yaml (needs a Windows binary)"
expect_output "a macOS config is skipped with its reason" "SKIP macos-edge.yaml (needs a macOS binary)"
expect_output "a FreeBSD config is skipped with its reason" "SKIP truenas-core-edge.yaml (needs a FreeBSD binary)"
expect_output "a Kubernetes manifest is skipped with its reason" "SKIP scrape-d-deployment.yaml (a Kubernetes manifest, not a collector config)"

printf 'image:\n  repository: x\nconfig:\n  receivers: {}\n' >"$SCRATCH/configs/k8s-values.yaml"
printf 'receivers:\n  gpu:\n' >"$SCRATCH/configs/gpu-edge-x.yaml"
expect_exit_code "the plan covers Helm values and the gpu edge" 0 "$VALIDATE" --dry-run "${bins[@]}" "$SCRATCH/configs/k8s-values.yaml" "$SCRATCH/configs/gpu-edge.yaml"
expect_output "Helm values are skipped with their reason" "SKIP k8s-values.yaml (Helm values, not a collector config)"
expect_output "the gpu edge config is skipped with its reason" "SKIP gpu-edge.yaml (needs the glibc edge build)"

# Placeholder values come from the config text.
cat >"$SCRATCH/configs/edge-env.yaml" <<'EOF'
receivers:
  prometheus:
    target: ${env:PROM_TARGET}
exporters:
  otlp:
    endpoint: ${env:OTLP_ENDPOINT}
    region: ${env:AWS_REGION}
    role: ${CW_ROLE_ARN}
    sub: ${env:GCP_AUDIT_SUBSCRIPTION}
    queue: ${env:ALB_SQS_URL}
    key: ${file:/etc/otelcol/idrac.pass}
    ca_file: /etc/otelcol/pve-ca.pem
    other: ${env:SOMETHING_ELSE}
    first: ${env:TCP_V4_OPEN}
    second: ${env:TCP_V4_CLOSED}
    filter:
      node_from_env_var: K8S_NODE_NAME
EOF
expect_exit_code "the dry run derives the environment" 0 "$VALIDATE" --dry-run "${bins[@]}" "$SCRATCH/configs/edge-env.yaml"
expect_output "an endpoint gets a URL" "ENV OTLP_ENDPOINT=http://127.0.0.1:4318"
expect_output "a region gets a region" "ENV AWS_REGION=us-east-1"
expect_output "a role gets an ARN" "ENV CW_ROLE_ARN=arn:aws:iam::111111111111:role/placeholder"
expect_output "a subscription gets the project path" "ENV GCP_AUDIT_SUBSCRIPTION=projects/placeholder/subscriptions/placeholder"
expect_output "a queue URL gets an SQS URL" "ENV ALB_SQS_URL=https://sqs.us-east-1.amazonaws.com/111111111111/placeholder"
expect_output "a target gets an address" "ENV PROM_TARGET=127.0.0.1"
expect_output "a node_from_env_var name gets a value" "ENV K8S_NODE_NAME=placeholder-value"
expect_output "an unknown name gets a plain value" "ENV SOMETHING_ELSE=placeholder-value"
expect_output "a file reference gets a placeholder file" "FILE /etc/otelcol/idrac.pass"
expect_output "a CA path gets a placeholder file" "FILE /etc/otelcol/pve-ca.pem"
v4_open="$(grep '^ENV TCP_V4_OPEN=' "$SCRATCH/out" | cut -d= -f2)"
v4_closed="$(grep '^ENV TCP_V4_CLOSED=' "$SCRATCH/out" | cut -d= -f2)"
if [ -n "$v4_open" ] && [ "$v4_open" != "$v4_closed" ]; then
  echo "PASS: two TCP targets get different addresses"
else
  echo "FAIL: two TCP targets get different addresses ($v4_open, $v4_closed)"
  failures=$((failures + 1))
fi

# A run: the stub docker stands for the container runtime.
cat >"$SCRATCH/bin/docker" <<'EOF'
#!/usr/bin/env bash
printf '%s\n' "$*" >>"$STUB_LOG"
case "$*" in
*fail-me.yaml*) echo "Error: a removed key"; exit 1 ;;
esac
exit 0
EOF
chmod +x "$SCRATCH/bin/docker"
printf 'receivers:\n  nop:\n' >"$SCRATCH/configs/edge-fail-me.yaml"
export STUB_LOG="$SCRATCH/docker.log"
: >"$STUB_LOG"
expect_exit_code "a config that validates passes" 0 \
  env DOCKER="$SCRATCH/bin/docker" "$VALIDATE" "${bins[@]}" --image test-image "$SCRATCH/configs/edge-a.yaml" "$SCRATCH/configs/windows-edge.yaml"
expect_output "the pass is named with its binary" "PASS edge-a.yaml (edge)"
expect_output "the skip is named" "SKIP windows-edge.yaml"
expect_output "the run reports a total" "1 passed, 0 failed, 1 skipped"
cp "$STUB_LOG" "$SCRATCH/out"
expect_output "the container has no network" "run --rm --network none"
expect_output "the image is the one named" "test-image"
expect_output "the binary is mounted" "$SCRATCH/bin/edge:/otelcol:ro"
expect_output "validate runs on the config" "validate --config"

expect_exit_code "a config that fails validation fails the run" 1 \
  env DOCKER="$SCRATCH/bin/docker" "$VALIDATE" "${bins[@]}" --image test-image "$SCRATCH/configs/edge-a.yaml" "$SCRATCH/configs/edge-fail-me.yaml"
expect_output "the failure is named" "FAIL edge-fail-me.yaml (edge)"
expect_output "the validate output is shown" "Error: a removed key"
expect_output "the run reports a failure count" "1 passed, 1 failed, 0 skipped"

# A relative binary or config path reaches the container as an absolute path.
(cd "$SCRATCH" && env DOCKER="$SCRATCH/bin/docker" "$VALIDATE" --edge bin/edge --gateway bin/gateway --scrape bin/scrape --image test-image configs/edge-a.yaml) >"$SCRATCH/out" 2>&1 || true
cp "$STUB_LOG" "$SCRATCH/out2"
if tail -1 "$SCRATCH/out2" | grep -q -- " -v $SCRATCH/bin/edge:/otelcol:ro " && tail -1 "$SCRATCH/out2" | grep -q -- " -v $SCRATCH/configs/edge-a.yaml:/config.yaml:ro "; then
  echo "PASS: relative paths are made absolute for the container"
else
  echo "FAIL: relative paths are made absolute for the container"
  tail -1 "$SCRATCH/out2"
  failures=$((failures + 1))
fi

# Usage errors.
expect_exit_code "a run with no image is a usage error" 2 \
  env DOCKER="$SCRATCH/bin/docker" "$VALIDATE" "${bins[@]}" "$SCRATCH/configs/edge-a.yaml"
expect_output "the missing image is named" "--image is required"
expect_exit_code "a missing binary is a usage error" 2 \
  env DOCKER="$SCRATCH/bin/docker" "$VALIDATE" --edge "$SCRATCH/bin/nope" --gateway "$SCRATCH/bin/gateway" --scrape "$SCRATCH/bin/scrape" --image x "$SCRATCH/configs/edge-a.yaml"
expect_output "the missing binary is named" "$SCRATCH/bin/nope does not exist"
expect_exit_code "an unknown option is a usage error" 2 "$VALIDATE" --bogus
expect_output "the unknown option is named" "unknown option --bogus"
expect_exit_code "a missing config is a usage error" 2 "$VALIDATE" --dry-run "${bins[@]}" "$SCRATCH/configs/nope.yaml"
expect_output "the missing config is named" "does not exist"

# The default list is every file of test/configs.
count="$(find "$ROOT/test/configs" -maxdepth 1 -name '*.yaml' | wc -l | tr -d ' ')"
expect_exit_code "the default dry run reads test/configs" 0 "$VALIDATE" --dry-run "${bins[@]}"
planned="$(grep -c -E '^(PLAN|SKIP) ' "$SCRATCH/out" || true)"
if [ "$planned" -eq "$count" ]; then
  echo "PASS: every file of test/configs is planned or skipped ($count)"
else
  echo "FAIL: every file of test/configs is planned or skipped (planned $planned, files $count)"
  failures=$((failures + 1))
fi
expect_no_output "no shipped config is left out of the plan" "no plan"

[ "$failures" -eq 0 ]
