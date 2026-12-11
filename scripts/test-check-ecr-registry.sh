#!/usr/bin/env bash
# Tests the justfile recipes that push to the internal ECR registry, with fake
# docker and aws commands. No network, no registry.
# Usage: test-check-ecr-registry.sh
# Exit: 0 all pass, 1 a case failed.
set -euo pipefail
unset CDPATH

ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)"
readonly ROOT
SCRATCH="$(mktemp -d)"
readonly SCRATCH
trap 'rm -rf "$SCRATCH"' EXIT
readonly VAR=OTELCOL_ECR_REGISTRY
readonly REGISTRY=123456789012.dkr.ecr.us-east-1.amazonaws.com

mkdir "$SCRATCH/bin"
for tool in docker aws; do
  cat >"$SCRATCH/bin/$tool" <<FAKE
#!/usr/bin/env bash
echo "$tool \$*" >>"$SCRATCH/calls"
echo "output of the fake $tool: \$*"
FAKE
  chmod +x "$SCRATCH/bin/$tool"
done

failures=0
pass() { echo "PASS: $1"; }
fail() {
  echo "FAIL: $1"
  sed 's/^/    /' "$SCRATCH/out"
  failures=$((failures + 1))
}

# recipe REGISTRY NAME : runs a recipe with the fakes; an empty REGISTRY removes VAR.
recipe() {
  local registry="$1" got=0
  shift
  : >"$SCRATCH/calls"
  if [ -n "$registry" ]; then
    env "$VAR=$registry" PATH="$SCRATCH/bin:$PATH" just --justfile "$ROOT/justfile" "$@" >"$SCRATCH/out" 2>&1 || got=$?
  else
    env -u "$VAR" PATH="$SCRATCH/bin:$PATH" just --justfile "$ROOT/justfile" "$@" >"$SCRATCH/out" 2>&1 || got=$?
  fi
  return "$got"
}

for name in docker-build-gateway docker-push-gateway release-gateway; do
  if recipe "" "$name"; then
    fail "$name fails when $VAR is unset"
  elif ! grep -q "$VAR is not set" "$SCRATCH/out"; then
    fail "$name names $VAR when it is unset"
  elif [ -s "$SCRATCH/calls" ]; then
    fail "$name calls neither docker nor aws when $VAR is unset"
  else
    pass "$name fails and names $VAR when it is unset"
  fi
done

for name in show-version default; do
  if recipe "" "$name"; then
    pass "$name works without $VAR"
  else
    fail "$name works without $VAR"
  fi
done

for name in docker-build-gateway docker-push-gateway; do
  if ! recipe "$REGISTRY" "$name"; then
    fail "$name runs when $VAR is set"
  elif ! grep -q "^docker .*$REGISTRY/otelcol-gateway:v" "$SCRATCH/calls"; then
    fail "$name passes the registry to docker"
  elif grep -q "$REGISTRY" "$SCRATCH/out"; then
    fail "$name does not echo the registry"
  else
    pass "$name uses $VAR and does not echo it"
  fi
done

if [ "$failures" -gt 0 ]; then
  echo "FAIL: $failures case(s)"
  exit 1
fi
echo "PASS: all cases"
