#!/usr/bin/env bash
# Runs `validate` of the built collectors on every sample config.
# Each config goes to the binary that carries its components: edge configs to
# the static Linux edge, gateway and cluster configs to the gateway, scrape
# configs to the scrape collector. Configs for a Windows, macOS or FreeBSD
# binary and Kubernetes manifests are listed as skipped, because this host
# cannot run them.
# A binary runs in a container with no network. Environment values come from
# the names in the config text (${NAME} and ${env:NAME}); each /etc/otelcol/FILE
# the config names gets a placeholder file there (a self-signed certificate
# for .pem and .crt). No real credential is used.
#
# Usage: validate-sample-configs.sh --image IMAGE [--edge BIN] [--gateway BIN]
#          [--scrape BIN] [--dry-run] [CONFIG...]
#   CONFIG  config files; default: test/configs/*.yaml
#   --image   container image that runs the static binaries (a pinned alpine)
#   --dry-run print the plan, the environment and the files; run nothing
# Env: DOCKER, the container command (default docker).
# Exit: 0 all run configs validate, 1 a config failed, 2 usage error.
set -euo pipefail
unset CDPATH

readonly PROGRAM="${0##*/}"
ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)" || {
  echo "$PROGRAM: cannot resolve the script directory" >&2
  exit 2
}
readonly ROOT
readonly DOCKER_CMD="${DOCKER:-docker}"

die() {
  echo "$PROGRAM: $*" >&2
  exit 2
}

edge_bin="$ROOT/build/edge-static/otelcol-edge"
gateway_bin="$ROOT/build/gateway/otelcol-gateway"
scrape_bin="$ROOT/build/scrape/otelcol-scrape"
image=""
dry_run=false
configs=()
while [ $# -gt 0 ]; do
  case "$1" in
  --edge | --gateway | --scrape | --image)
    [ $# -ge 2 ] || die "$1 needs a value"
    case "$1" in
    --edge) edge_bin="$2" ;;
    --gateway) gateway_bin="$2" ;;
    --scrape) scrape_bin="$2" ;;
    --image) image="$2" ;;
    esac
    shift
    ;;
  --dry-run) dry_run=true ;;
  -*) die "unknown option $1" ;;
  *) configs+=("$1") ;;
  esac
  shift
done
if [ ${#configs[@]} -eq 0 ]; then
  for config in "$ROOT"/test/configs/*.yaml; do
    configs+=("$config")
  done
fi
for config in "${configs[@]}"; do
  [ -f "$config" ] || die "$config does not exist"
done
for bin in "$edge_bin" "$gateway_bin" "$scrape_bin"; do
  [ -f "$bin" ] || die "$bin does not exist"
done

# Docker reads a relative -v source as a volume name, so every path is absolute.
absolute() {
  case "$1" in
  /*) printf '%s\n' "$1" ;;
  *) printf '%s/%s\n' "$PWD" "$1" ;;
  esac
}
edge_bin="$(absolute "$edge_bin")"
gateway_bin="$(absolute "$gateway_bin")"
scrape_bin="$(absolute "$scrape_bin")"
for i in "${!configs[@]}"; do
  configs[i]="$(absolute "${configs[i]}")"
done
[ "$dry_run" = true ] || [ -n "$image" ] || die "--image is required"

# Prints "edge", "gateway" or "scrape" for a config that can run here, or
# "skip REASON" for one that cannot.
classify() {
  local name="${1##*/}"
  name="${name%.yaml}"
  if grep -q -E '^kind:' "$1"; then
    echo "skip a Kubernetes manifest, not a collector config"
    return
  fi
  if grep -q -E '^(image|config):' "$1"; then
    echo "skip Helm values, not a collector config"
    return
  fi
  case "$name" in
  gpu-edge) echo "skip needs the glibc edge build" ;;
  windows-*) echo "skip needs a Windows binary" ;;
  macos-*) echo "skip needs a macOS binary" ;;
  truenas-* | *freebsd*) echo "skip needs a FreeBSD binary" ;;
  gateway-* | local-gateway | gpu-gateway | k8s-cluster*) echo gateway ;;
  scrape-* | scrape) echo scrape ;;
  *) echo edge ;;
  esac
}

# Prints a value that satisfies the check a component makes at validate time.
placeholder_value() {
  local name="$1" port
  case "$name" in
  TCP_V4_*)
    port=$((10000 + $(printf '%s' "$name" | cksum | cut -d' ' -f1) % 20000))
    echo "127.0.0.1:$port"
    ;;
  TCP_V6_*)
    port=$((10000 + $(printf '%s' "$name" | cksum | cut -d' ' -f1) % 20000))
    echo "[::1]:$port"
    ;;
  *SUBSCRIPTION) echo "projects/placeholder/subscriptions/placeholder" ;;
  *SQS_URL) echo "https://sqs.us-east-1.amazonaws.com/111111111111/placeholder" ;;
  AZ_EH_CONN) echo "Endpoint=sb://placeholder.servicebus.windows.net/;SharedAccessKeyName=placeholder;SharedAccessKey=cGxhY2Vob2xkZXI=;EntityPath=placeholder" ;; # gitleaks:allow
  *ENDPOINT | PROM_OUT) echo "http://127.0.0.1:4318" ;;
  *REGION) echo "us-east-1" ;;
  *ROLE_ARN) echo "arn:aws:iam::111111111111:role/placeholder" ;;
  *ACCOUNT_ID) echo "111111111111" ;;
  *HOST | *ADDRESS | *TARGET) echo "127.0.0.1" ;;
  *) echo "placeholder-value" ;;
  esac
}

env_names() {
  {
    grep -o -E '\$\{env:[A-Za-z_][A-Za-z0-9_]*' "$1" | sed -E 's/^\$\{env://' || true
    grep -o -E '\$\{[A-Z][A-Z0-9_]*[}:]' "$1" | sed -E 's/^\$\{//; s/[}:]$//' || true
    grep -o -E 'node_from_env_var:[[:space:]]*[A-Za-z_][A-Za-z0-9_]*' "$1" | sed -E 's/^.*:[[:space:]]*//' || true
  } | LC_ALL=C sort -u
}

file_names() {
  grep -o -E '/etc/otelcol/[A-Za-z0-9_./-]+' "$1" | LC_ALL=C sort -u || true
}

WORK_DIR=""
if [ "$dry_run" = false ]; then
  mkdir -p "$ROOT/build"
  WORK_DIR="$(mktemp -d "$ROOT/build/validate-configs.XXXXXX")" || die "cannot create a scratch directory"
  trap 'rm -rf "$WORK_DIR"' EXIT
  CERT="$WORK_DIR/placeholder.pem"
  openssl req -x509 -newkey rsa:2048 -nodes -subj "/CN=placeholder" -days 2 \
    -keyout "$WORK_DIR/placeholder.key" -out "$CERT" >/dev/null 2>&1 || die "openssl cannot make a placeholder certificate"
fi

passed=0
failed=0
skipped=0
for config in "${configs[@]}"; do
  name="${config##*/}"
  target="$(classify "$config")"
  case "$target" in
  skip*)
    echo "SKIP $name (${target#skip })"
    skipped=$((skipped + 1))
    continue
    ;;
  esac
  if [ "$dry_run" = true ]; then
    echo "PLAN $name $target"
    for var in $(env_names "$config"); do
      echo "ENV $var=$(placeholder_value "$var")"
    done
    for file in $(file_names "$config"); do
      echo "FILE $file"
    done
    continue
  fi
  case "$target" in
  edge) bin="$edge_bin" ;;
  gateway) bin="$gateway_bin" ;;
  scrape) bin="$scrape_bin" ;;
  esac
  run_dir="$WORK_DIR/$name"
  mkdir -p "$run_dir/files"
  : >"$run_dir/env"
  for var in $(env_names "$config"); do
    echo "$var=$(placeholder_value "$var")" >>"$run_dir/env"
  done
  for file in $(file_names "$config"); do
    case "$file" in
    *.pem | *.crt)
      cp "$CERT" "$run_dir/files/${file##*/}"
      ;;
    *) echo "placeholder" >"$run_dir/files/${file##*/}" ;;
    esac
  done
  status=0
  "$DOCKER_CMD" run --rm --network none --env-file "$run_dir/env" \
    -v "$bin:/otelcol:ro" -v "$ROOT:/w:ro" -v "$run_dir/files:/etc/otelcol:ro" \
    -v "$config:/config.yaml:ro" -w /w "$image" \
    /otelcol validate --config /config.yaml >"$run_dir/out" 2>&1 || status=$?
  if [ "$status" -eq 0 ]; then
    echo "PASS $name ($target)"
    passed=$((passed + 1))
  else
    echo "FAIL $name ($target)"
    grep -v -E 'Sentry' "$run_dir/out" | head -12 | sed 's/^/    /'
    failed=$((failed + 1))
  fi
done

[ "$dry_run" = true ] && exit 0
echo "$passed passed, $failed failed, $skipped skipped"
[ "$failed" -eq 0 ]
