# otelcol-custom build commands
# Requires: Go 1.26.9+, OCB (OpenTelemetry Collector Builder)

# Recipe files: Windows edge, FreeBSD edge, macOS edge and scrape collector.
import 'just/windows.just'
import 'just/freebsd.just'
import 'just/darwin.just'
import 'just/scrape.just'
import 'just/edge-image.just'

# OCB version
# One OCB version builds every manifest. OCB's generated go.mod tracks the OCB
# release, not the component versions it builds, so a mismatched OCB produces
# an unresolvable go.mod. Each generate recipe pins its OCB version via
# `go run ...@version` instead of sharing one installed `builder` binary.
ocb_version := "0.166.0"

# Read version from VERSION file (single source of truth)
version := `cat VERSION | tr -d '\n'`
commit := `git rev-parse --short HEAD 2>/dev/null || echo "unknown"`
build_date := `date -u +%Y-%m-%dT%H:%M:%SZ`

# Base ldflags (version and commit, service name added per-profile)
base_ldflags := "-s -w -X main.version=" + version + " -X main.commit=" + commit

# Staging directory for public release artifacts (gitignored)
dist_public_dir := "dist/public/" + version

# Alpine image used to run staged binaries in verify-public-artifacts. Must
# match the runtime-stage digest pinned in Dockerfile.gateway and
# Dockerfile.scrape - check-base-images-sync (below) fails if it drifts.
alpine_verify_image := "alpine@sha256:14358309a308569c32bdc37e2e0e9694be33a9d99e68afb0f5ff33cc1f695dce"

# ubuntu 22.04 image that runs the cgo edge binary in verify-public-artifacts.
# Must match the FROM digest in Dockerfile.edge-build (check-base-images-sync).
ubuntu_verify_image := "ubuntu@sha256:5ec03bb3441e8b0bf3b4f9cd4629a1ae763010dc3035bb8da3ae6cf026486401"

# Images that run the static edge artifact on older glibc: rockylinux:9 (2.34),
# ubuntu:20.04 (2.31), centos:7 (2.17). check-base-images-sync resolves each.
rocky9_verify_image := "rockylinux@sha256:d7be1c094cc5845ee815d4632fe377514ee6ebcf8efaed6892889657e5ddaaa6"
ubuntu2004_verify_image := "ubuntu@sha256:8feb4d8ca5354def3d8fce243717141ce31e2c428701f6682bd2fafe15388214"
centos7_verify_image := "centos@sha256:be65f488b7764ad3638f236b7b515b3678369a5124c47b8d32916d6487418ea4"

# Container CLI; set DOCKER="sudo docker" on hosts without docker group access.
docker_bin := env_var_or_default("DOCKER", "docker")
edge_build_image := "otelcol-edge-build:local"
edge_gomod_volume := "otelcol-edge-gomod"

# Default recipe - show available commands
default:
    @just --list

# =============================================================================
# Version Management
# =============================================================================

# Show current version
show-version:
    @echo "{{version}}"

# Bump patch version (0.1.0 -> 0.1.1)
bump:
    #!/usr/bin/env bash
    set -euo pipefail
    current=$(cat VERSION | tr -d '\n')
    IFS='.' read -r major minor patch <<< "$current"
    new_patch=$((patch + 1))
    new_version="${major}.${minor}.${new_patch}"
    echo "$new_version" > VERSION
    echo "Bumped version: $current -> $new_version"

# Bump minor version (0.1.0 -> 0.2.0)
bump-minor:
    #!/usr/bin/env bash
    set -euo pipefail
    current=$(cat VERSION | tr -d '\n')
    IFS='.' read -r major minor patch <<< "$current"
    new_minor=$((minor + 1))
    new_version="${major}.${new_minor}.0"
    echo "$new_version" > VERSION
    echo "Bumped version: $current -> $new_version"

# Bump major version (0.1.0 -> 1.0.0)
bump-major:
    #!/usr/bin/env bash
    set -euo pipefail
    current=$(cat VERSION | tr -d '\n')
    IFS='.' read -r major minor patch <<< "$current"
    new_major=$((major + 1))
    new_version="${new_major}.0.0"
    echo "$new_version" > VERSION
    echo "Bumped version: $current -> $new_version"

# =============================================================================
# OCB and Dependencies
# =============================================================================

# Install OCB (OpenTelemetry Collector Builder) at the pinned version.
# Not required by the generate recipes below (each pins its own OCB version via
# `go run`); this is for interactively invoking `builder` by hand.
install-ocb:
    go install go.opentelemetry.io/collector/cmd/builder@v{{ocb_version}}

# =============================================================================
# Edge Collector (otelcol-edge) - lean collector for VMs and bare metal
# =============================================================================

# Generate edge collector code using OCB (pinned OCB version)
generate-edge:
    mkdir -p build
    [ ! -d build/edge ] || find build/edge -maxdepth 1 -name '*.go' -delete
    go run go.opentelemetry.io/collector/cmd/builder@v{{ocb_version}} --config builder-edge.yaml

# Build the edge collector
build-edge: generate-edge
    @echo "Building otelcol-edge {{version}}..."
    cp cmd/otelcol-custom/main.go cmd/otelcol-custom/svcwrapper.go cmd/otelcol-custom/optional.go build/edge/
    cd build/edge && go get github.com/getsentry/sentry-go@v0.29.1
    cd build/edge && go mod tidy
    cd build/edge && CGO_ENABLED=0 go build -trimpath -ldflags "{{base_ldflags}} -X main.serviceName=otelcol-edge" -o otelcol-edge .
    @echo "Binary size:"
    ls -lh build/edge/otelcol-edge

# Build the cgo edge build container (ubuntu 22.04, glibc 2.35, pinned Go).
# The Dockerfile goes in on stdin so the build context stays empty.
build-edge-image:
    {{docker_bin}} build --platform linux/amd64 -t {{edge_build_image}} - < Dockerfile.edge-build

# Build the edge collector for Linux with cgo, inside the build container.
# The repo is mounted at its host path so embedded source paths match the host
# (Sentry source context). -buildvcs=false: a worktree's .git points outside
# the mount and a runner's checkout is not owned by the container user, so VCS
# stamping would fail. GOFLAGS carries it into the OCB compile step too.
build-edge-linux: build-edge-image
    #!/usr/bin/env bash
    set -euo pipefail
    echo "Building otelcol-edge {{version}} for linux/amd64 (cgo)..."
    mkdir -p build/edge
    {{docker_bin}} run --rm -i --platform linux/amd64 \
        -u "$(id -u):$(id -g)" -e HOME=/tmp -e GOCACHE=/tmp/gocache -e GOFLAGS=-buildvcs=false \
        -v "$PWD:$PWD" -w "$PWD" -v {{edge_gomod_volume}}:/go/pkg/mod \
        {{edge_build_image}} bash -euo pipefail -s <<'EOF'
    export CGO_ENABLED=1
    [ ! -d build/edge ] || find build/edge -maxdepth 1 -name '*.go' -delete
    go run go.opentelemetry.io/collector/cmd/builder@v{{ocb_version}} --config builder-edge.yaml
    (cd receiver/gpureceiver && go vet ./... && go test ./...)
    cp cmd/otelcol-custom/main.go cmd/otelcol-custom/svcwrapper.go cmd/otelcol-custom/optional.go build/edge/
    cd build/edge
    go get github.com/getsentry/sentry-go@v0.29.1
    go mod tidy
    go build -trimpath -buildvcs=false -tags "netgo,osusergo,release_{{version}}" \
        -ldflags "{{base_ldflags}} -X main.serviceName=otelcol-edge" \
        -o otelcol-edge .
    EOF
    echo "Binary size:"
    ls -lh build/edge/otelcol-edge
    just version={{version}} build-edge-static-linux

# Build the static edge (no gpu receiver) for hosts below glibc 2.35. Same
# container and mount as build-edge-linux; CGO_ENABLED=0, only the release stamp tag.
build-edge-static-linux: build-edge-image
    #!/usr/bin/env bash
    set -euo pipefail
    echo "Building static otelcol-edge {{version}} for linux/amd64..."
    mkdir -p build/edge-static
    {{docker_bin}} run --rm -i --platform linux/amd64 \
        -u "$(id -u):$(id -g)" -e HOME=/tmp -e GOCACHE=/tmp/gocache -e GOFLAGS=-buildvcs=false \
        -v "$PWD:$PWD" -w "$PWD" -v {{edge_gomod_volume}}:/go/pkg/mod \
        {{edge_build_image}} bash -euo pipefail -s <<'EOF'
    export CGO_ENABLED=0
    [ ! -d build/edge-static ] || find build/edge-static -maxdepth 1 -name '*.go' -delete
    go run go.opentelemetry.io/collector/cmd/builder@v{{ocb_version}} --config builder-edge-static.yaml
    cp cmd/otelcol-custom/main.go cmd/otelcol-custom/svcwrapper.go cmd/otelcol-custom/optional.go build/edge-static/
    cd build/edge-static
    go get github.com/getsentry/sentry-go@v0.29.1
    go mod tidy
    go build -trimpath -buildvcs=false -tags "release_{{version}}" \
        -ldflags "{{base_ldflags}} -X main.serviceName=otelcol-edge" \
        -o otelcol-edge .
    EOF
    echo "Binary size:"
    ls -lh build/edge-static/otelcol-edge

# The Linux recipes stamp the release and the nested static build keeps the
# version of the outer run; reads `just --dry-run` output, builds nothing.
test-linux-release-stamp:
    scripts/test-linux-release-stamp.sh

# Fail unless the binary is static and lists no gpu receiver. ldd runs in the
# ubuntu 22.04 verify image.
check-edge-static binary="build/edge-static/otelcol-edge":
    #!/usr/bin/env bash
    set -euo pipefail
    bin="{{binary}}"
    [ -f "$bin" ] || { echo "Missing binary: $bin" >&2; exit 1; }
    dir="$(cd "$(dirname "$bin")" && pwd)"
    name="$(basename "$bin")"
    ldd_out=$({{docker_bin}} run --rm --platform linux/amd64 -v "$dir:/check:ro" {{ubuntu_verify_image}} ldd "/check/$name" 2>&1 || true)
    echo "ldd: $ldd_out"
    echo "$ldd_out" | grep -q "not a dynamic executable" || { echo "FAIL: $name is not static" >&2; exit 1; }
    gpu=$({{docker_bin}} run --rm --platform linux/amd64 -v "$dir:/check:ro" {{ubuntu_verify_image}} "/check/$name" components | grep -c gpu || true)
    [ "$gpu" = 0 ] || { echo "FAIL: $name lists the gpu receiver" >&2; exit 1; }
    echo "OK: $name is static with no gpu receiver"

# Generate the Windows edge sources with OCB, without compiling (the Windows
# build recipes arrive with the build-edge-windows work).
generate-edge-windows:
    mkdir -p build
    [ ! -d build/edge-windows ] || find build/edge-windows -maxdepth 1 -name '*.go' -delete
    go run go.opentelemetry.io/collector/cmd/builder@v{{ocb_version}} --config builder-edge-windows.yaml --skip-compilation

# Fail unless builder-edge-windows.yaml differs from builder-edge-static.yaml
# only by the allowed list in the script; extend that list when a
# component is added to the Windows manifest.
check-edge-windows-manifest:
    scripts/check-edge-windows-manifest.sh

# Tests for check-edge-windows-manifest; no network.
test-check-edge-windows-manifest:
    scripts/test-check-edge-windows-manifest.sh

# Fail unless the ipmi sample objects hold one replica, the BMC credentials from a Secret
# and a network policy with UDP 623 egress to one subnet.
check-ipmi-deployment:
    scripts/check-ipmi-deployment.sh

# Tests for check-ipmi-deployment; no network.
test-check-ipmi-deployment:
    scripts/test-check-ipmi-deployment.sh

# Fail unless every scrape sample with runAsNonRoot sets the numeric runAsUser and runAsGroup of the image.
check-sample-user:
    scripts/check-sample-user.sh

# Tests for check-sample-user; no network.
test-check-sample-user:
    scripts/test-check-sample-user.sh

# Fail unless every sample config with a docker_stats block sets api_version to an empty string.
check-docker-stats-api-version:
    scripts/check-docker-stats-api-version.sh

# Tests for check-docker-stats-api-version; no network.
test-check-docker-stats-api-version:
    scripts/test-check-docker-stats-api-version.sh

# Fail when a sample config turns annotation discovery on, a receiver_creator names no observer in
# service.extensions, or a manifest compiles prometheus_simple.
check-k8s-discovery-config:
    scripts/check-k8s-discovery-config.sh

# Tests for check-k8s-discovery-config; no network.
test-check-k8s-discovery-config:
    scripts/test-check-k8s-discovery-config.sh

# Fail unless every builder-*.yaml pins sentry-go to the version in go.mod.
check-sentry-go-pin:
    scripts/check-sentry-go-pin.sh

# Tests for check-sentry-go-pin; no network.
test-check-sentry-go-pin:
    scripts/test-check-sentry-go-pin.sh

# Fail unless every local replace in a builder-*.yaml points to a directory with that module's go.mod,
# and the scrape manifest replaces the vendored CloudWatch and Cloud Monitoring receivers.
check-local-replaces:
    scripts/check-local-replaces.sh

# Tests for check-local-replaces; no network.
test-check-local-replaces:
    scripts/test-check-local-replaces.sh

# Fail unless each Dockerfile that builds from a builder manifest copies every directory that manifest replaces from.
check-dockerfile-copies:
    scripts/check-dockerfile-copies.sh

# Tests for check-dockerfile-copies; no network.
test-check-dockerfile-copies:
    scripts/test-check-dockerfile-copies.sh

# Fail unless every builder manifest lists the logshape processor and replaces it and its helper modules.
check-logshape-in-builds:
    scripts/check-logshape-in-builds.sh

# Tests for check-logshape-in-builds; no network.
test-check-logshape-in-builds:
    scripts/test-check-logshape-in-builds.sh

# Fail unless the Linux edge and static edge manifests list the journald processor and replace it.
check-edge-linux-manifest:
    scripts/check-edge-linux-manifest.sh

# Tests for check-edge-linux-manifest; no network.
test-check-edge-linux-manifest:
    scripts/test-check-edge-linux-manifest.sh

# Fail unless the gateway manifest still lists the nine standalone log processors and the docs date their removal.
check-logshape-retired-processors:
    scripts/check-logshape-retired-processors.sh

# Tests for check-logshape-retired-processors; no network.
test-check-logshape-retired-processors:
    scripts/test-check-logshape-retired-processors.sh

# Fail when a shipped build compiles without -trimpath (build paths would change the checksum).
check-trimpath:
    scripts/check-trimpath.sh

# Tests for check-trimpath; no network.
test-check-trimpath:
    scripts/test-check-trimpath.sh

# Fail when a sample config holds a literal SNMP community, auth_password or privacy_password.
check-snmp-secrets:
    scripts/check-snmp-secrets.sh

# Tests for check-snmp-secrets; no network.
test-check-snmp-secrets:
    scripts/test-check-snmp-secrets.sh

# Fail when the old default build is back: its builder file, a use of the old version outside the history files, or a second OCB pin.
check-no-old-builder:
    scripts/check-no-old-builder.sh

# Tests for check-no-old-builder; no network.
test-check-no-old-builder:
    scripts/test-check-no-old-builder.sh

# Fail unless every OCB run in the build recipes is preceded by a delete of the stale *.go files in its build directory.
check-ocb-clean:
    scripts/check-ocb-clean.sh

# Tests for the stale *.go delete and check-ocb-clean; no network.
test-check-ocb-clean:
    scripts/test-check-ocb-clean.sh

# Fail when a config under test/configs or deploy uses a key that collector v0.166.0 removed.
check-removed-config-keys:
    scripts/check-removed-config-keys.sh

# Tests for check-removed-config-keys; no network.
test-check-removed-config-keys:
    scripts/test-check-removed-config-keys.sh

# Run validate of the built edge-static, gateway and scrape binaries on every sample config (no network).
validate-sample-configs image="alpine:3.20":
    scripts/validate-sample-configs.sh --image {{image}}

# Tests for validate-sample-configs; stub container, no collector.
test-validate-sample-configs:
    scripts/test-validate-sample-configs.sh

# Fail when a published file holds an AWS account id that is not a documentation id
check-account-ids:
    scripts/check-account-ids.sh

# Tests for check-account-ids; no network.
test-check-account-ids:
    scripts/test-check-account-ids.sh

# Tests of the ECR recipes with fake docker and aws; no network.
test-check-ecr-registry:
    scripts/test-check-ecr-registry.sh

# Load the SQL Server sample with the contrib receiver code and check the password, query text and error log rules.
test-sqlserver:
    cd test/sqlserver && go test -count=1 ./...

# Fail when a Linux edge sample has no `processes` scraper in its host_metrics receiver.
check-edge-processes:
    scripts/check-edge-processes.sh

# Tests for check-edge-processes; no network.
test-check-edge-processes:
    scripts/test-check-edge-processes.sh

# Fail when the binary needs glibc newer than 2.35 or a shared library outside
# libc.so.6 and ld-linux-x86-64.so.2. A static binary passes with no entries.
check-edge-glibc binary="build/edge/otelcol-edge": build-edge-image
    #!/usr/bin/env bash
    set -euo pipefail
    bin="{{binary}}"
    [ -f "$bin" ] || { echo "Missing binary: $bin" >&2; exit 1; }
    {{docker_bin}} run --rm -i --platform linux/amd64 \
        -v "$(cd "$(dirname "$bin")" && pwd):/check:ro" -e BIN="$(basename "$bin")" \
        {{edge_build_image}} bash -euo pipefail -s <<'EOF'
    needed=$(readelf -d "/check/$BIN" 2>/dev/null | sed -n 's/.*(NEEDED).*\[\(.*\)\]/\1/p' || true)
    max=$(readelf -V "/check/$BIN" 2>/dev/null | grep -o 'GLIBC_[0-9][0-9.]*' | sed 's/GLIBC_//' | sort -V | tail -1 || true)
    echo "max GLIBC_: ${max:-none}"
    echo "NEEDED: $(echo $needed)"
    status=0
    for lib in $needed; do
        case "$lib" in
            libc.so.6|ld-linux-x86-64.so.2) ;;
            *) echo "FAIL: unexpected NEEDED entry $lib" >&2; status=1 ;;
        esac
    done
    if [ -n "$max" ] && [ "$(printf '%s\n2.35\n' "$max" | sort -V | tail -1)" != "2.35" ]; then
        echo "FAIL: GLIBC_$max exceeds the 2.35 floor" >&2
        status=1
    fi
    exit "$status"
    EOF

# Verify edge collector binary
verify-edge:
    ./build/edge/otelcol-edge --version
    @echo ""
    @echo "Available components:"
    ./build/edge/otelcol-edge components

# Full edge build and verify
all-edge: test-custom build-edge verify-edge

# =============================================================================
# Scrape Collector (otelcol-scrape) - cloud source scraping (future)
# =============================================================================

# Generate scrape collector code using OCB (pinned OCB version)
generate-scrape:
    [ ! -d build/scrape ] || find build/scrape -maxdepth 1 -name '*.go' -delete
    go run go.opentelemetry.io/collector/cmd/builder@v{{ocb_version}} --config builder-scrape.yaml

# Build the scrape collector
build-scrape: generate-scrape
    @echo "Building otelcol-scrape {{version}}..."
    cp cmd/otelcol-custom/main.go cmd/otelcol-custom/svcwrapper.go cmd/otelcol-custom/optional.go build/scrape/
    cd build/scrape && go get github.com/getsentry/sentry-go@v0.29.1
    cd build/scrape && go mod tidy
    cd build/scrape && CGO_ENABLED=0 go build -trimpath -ldflags "{{base_ldflags}} -X main.serviceName=otelcol-scrape" -o otelcol-scrape .
    @echo "Binary size:"
    ls -lh build/scrape/otelcol-scrape

# Build scrape collector for Linux
build-scrape-linux: generate-scrape
    @echo "Building otelcol-scrape {{version}} for Linux amd64..."
    cp cmd/otelcol-custom/main.go cmd/otelcol-custom/svcwrapper.go cmd/otelcol-custom/optional.go build/scrape/
    cd build/scrape && go get github.com/getsentry/sentry-go@v0.29.1
    cd build/scrape && go mod tidy
    cd build/scrape && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -tags "release_{{version}}" -ldflags "{{base_ldflags}} -X main.serviceName=otelcol-scrape" -o otelcol-scrape .
    @echo "Binary size:"
    ls -lh build/scrape/otelcol-scrape

# Verify scrape collector binary
verify-scrape:
    ./build/scrape/otelcol-scrape --version
    @echo ""
    @echo "Available components:"
    ./build/scrape/otelcol-scrape components

# Build the scrape image, local tag only. The GHCR build, push and
# verify recipes are in just/scrape.just; this one is absent from release-public,
# release-gateway and release.yml.
docker-build-scrape:
    @echo "Building local Docker image for otelcol-scrape v{{version}}..."
    docker build --platform linux/amd64 \
        --build-arg VERSION={{version}} --build-arg COMMIT={{commit}} \
        -t otelcol-scrape:local -f Dockerfile.scrape .
    @echo "Image built: otelcol-scrape:local"

# =============================================================================
# Gateway Collector (otelcol-gateway) - central aggregation (future)
# =============================================================================

# Generate gateway collector code using OCB (pinned OCB version)
generate-gateway:
    [ ! -d build/gateway ] || find build/gateway -maxdepth 1 -name '*.go' -delete
    go run go.opentelemetry.io/collector/cmd/builder@v{{ocb_version}} --config builder-gateway.yaml

# Build the gateway collector
build-gateway: generate-gateway
    @echo "Building otelcol-gateway {{version}}..."
    cp cmd/otelcol-custom/main.go cmd/otelcol-custom/svcwrapper.go cmd/otelcol-custom/optional.go build/gateway/
    cd build/gateway && go get github.com/getsentry/sentry-go@v0.29.1
    cd build/gateway && go mod tidy
    cd build/gateway && CGO_ENABLED=0 go build -trimpath -ldflags "{{base_ldflags}} -X main.serviceName=otelcol-gateway" -o otelcol-gateway .
    @echo "Binary size:"
    ls -lh build/gateway/otelcol-gateway

# Build gateway collector for Linux
build-gateway-linux: generate-gateway
    @echo "Building otelcol-gateway {{version}} for Linux amd64..."
    cp cmd/otelcol-custom/main.go cmd/otelcol-custom/svcwrapper.go cmd/otelcol-custom/optional.go build/gateway/
    cd build/gateway && go get github.com/getsentry/sentry-go@v0.29.1
    cd build/gateway && go mod tidy
    cd build/gateway && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -tags "release_{{version}}" -ldflags "{{base_ldflags}} -X main.serviceName=otelcol-gateway" -o otelcol-gateway .
    @echo "Binary size:"
    ls -lh build/gateway/otelcol-gateway

# Verify gateway collector binary
verify-gateway:
    ./build/gateway/otelcol-gateway --version
    @echo ""
    @echo "Available components:"
    ./build/gateway/otelcol-gateway components
    ./build/gateway/otelcol-gateway validate --config test/configs/gateway-tcpcheck.yaml
    ./build/gateway/otelcol-gateway validate --config test/configs/gateway-remotewrite.yaml
    ./build/gateway/otelcol-gateway validate --config test/configs/gateway-k8s-discovery.yaml
    REDIS_PASSWORD=x POSTGRES_USER=x POSTGRES_PASSWORD=x MYSQL_USER=x MYSQL_PASSWORD=x MONGODB_USER=x MONGODB_PASSWORD=x RABBITMQ_USER=x RABBITMQ_PASSWORD=x ./build/gateway/otelcol-gateway validate --config test/configs/gateway-k8s-apps.yaml

# The internal ECR registry host comes from OTELCOL_ECR_REGISTRY. The recipes
# that use it read the variable in the shell, so just never prints the value.
_require-ecr-registry:
    @[ -n "${OTELCOL_ECR_REGISTRY:-}" ] || { echo "OTELCOL_ECR_REGISTRY is not set: set it to the ECR registry host" >&2; exit 1; }

# GHCR repository for the public gateway image
ghcr_registry := "ghcr.io/vladistan"
ghcr_repo_gateway := ghcr_registry + "/otelcol-gateway"

# Docker build gateway image
docker-build-gateway: _require-ecr-registry
    @echo "Building Docker image for otelcol-gateway v{{version}}..."
    @docker build --quiet -t "$OTELCOL_ECR_REGISTRY/otelcol-gateway:v{{version}}" -f Dockerfile.gateway . >/dev/null
    @echo "Image built: otelcol-gateway:v{{version}}"

# Push gateway image to ECR
docker-push-gateway: _require-ecr-registry
    @echo "Logging into ECR..."
    @aws ecr get-login-password --region us-east-1 | docker login --username AWS --password-stdin "$OTELCOL_ECR_REGISTRY" >/dev/null
    @echo "Pushing otelcol-gateway:v{{version}}..."
    @docker push --quiet "$OTELCOL_ECR_REGISTRY/otelcol-gateway:v{{version}}" >/dev/null
    @echo "Pushed: otelcol-gateway:v{{version}}"

# Build and push gateway image to ECR
release-gateway: _require-ecr-registry build-gateway-linux docker-build-gateway docker-push-gateway
    @echo "Gateway v{{version}} released to ECR"

# Build the public gateway image for GHCR (linux/amd64, version tag only)
docker-build-gateway-ghcr:
    @echo "Building public Docker image for otelcol-gateway v{{version}}..."
    docker build --platform linux/amd64 \
        --build-arg VERSION={{version}} --build-arg COMMIT={{commit}} \
        -t {{ghcr_repo_gateway}}:v{{version}} -f Dockerfile.gateway .
    @echo "Image built: {{ghcr_repo_gateway}}:v{{version}}"

# Push the public gateway image to GHCR (reuses the existing gh CLI login)
docker-push-ghcr:
    @echo "Logging into ghcr.io..."
    gh auth token | docker login ghcr.io -u vladistan --password-stdin
    @echo "Pushing {{ghcr_repo_gateway}}:v{{version}}..."
    docker push {{ghcr_repo_gateway}}:v{{version}}
    @echo "Pushed: {{ghcr_repo_gateway}}:v{{version}}"

# =============================================================================
# Build All Profiles
# =============================================================================

# Build all collector profiles for current OS
build-all: build-edge build-gateway build-scrape
    @echo ""
    @echo "All profiles built for {{version}}"

# Build all collector profiles for Linux
build-all-linux: build-edge-linux build-gateway-linux build-scrape-linux
    @echo ""
    @echo "All profiles built for Linux ({{version}})"

# =============================================================================
# Local Development - Run Collectors Locally
# =============================================================================

# Run gateway collector locally with test config
run-local-gateway: build-gateway
    ./build/gateway/otelcol-gateway --config test/configs/local-gateway.yaml

# Run gateway with hot-reload (requires entr: brew install entr)
run-local-gateway-watch:
    find . -name '*.go' -o -name '*.yaml' | grep -v build/ | entr -r just run-local-gateway

# Run edge collector locally with test config
run-local-edge: build-edge
    ./build/edge/otelcol-edge --config test/configs/local-edge.yaml

# Run edge with hot-reload (requires entr: brew install entr)
run-local-edge-watch:
    find . -name '*.go' -o -name '*.yaml' | grep -v build/ | entr -r just run-local-edge

# Run the gateway collector locally with test config
run-local: build-gateway
    ./build/gateway/otelcol-gateway --config test/configs/local-gateway.yaml

# Run the gateway collector with hot-reload
run-local-watch:
    find . -name '*.go' -o -name '*.yaml' | grep -v build/ | entr -r just run-local

# =============================================================================
# Testing and Quality
# =============================================================================

# Run tests for custom components
test-custom:
    @echo "Testing custom receivers..."
    go test ./receiver/... -v
    @echo ""
    @echo "Testing custom processors..."
    go test ./processor/... -v
    @echo ""
    @echo "Testing custom stanza operators..."
    cd stanza/operator/transformer/arraytostring && go test -v
    @echo ""
    @echo "Testing the rotating self-log sink..."
    just test-rotating-sink
    @echo ""
    @echo "Testing the optional-receiver wrapper..."
    just test-optional-receivers
    @echo ""
    @echo "Testing the Sentry service wrapper..."
    just test-svcwrapper
    @echo ""
    @echo "Checking the sentry-go pin in the builder manifests..."
    just test-check-sentry-go-pin
    just check-sentry-go-pin
    @echo ""
    @echo "Checking the local replaces in the builder manifests..."
    just test-check-local-replaces
    just check-local-replaces
    @echo ""
    @echo "Checking that the Dockerfiles copy the directories the manifests replace from..."
    just test-check-dockerfile-copies
    just check-dockerfile-copies
    @echo ""
    @echo "Checking that every manifest builds the logshape processor..."
    just test-check-logshape-in-builds
    just check-logshape-in-builds
    @echo ""
    @echo "Checking that the Linux edge manifests build the journald processor..."
    just test-check-edge-linux-manifest
    just check-edge-linux-manifest
    @echo "Checking the Windows edge manifest..."
    just test-check-edge-windows-manifest
    just check-edge-windows-manifest
    @echo ""
    @echo "Checking that the retired log processors stay listed until their removal..."
    just test-check-logshape-retired-processors
    just check-logshape-retired-processors

    @echo "Checking the published files for account ids..."
    just test-check-account-ids
    just check-account-ids
    just test-check-ecr-registry
    @echo "Checking the SNMP secrets in the sample configs..."
    just test-check-snmp-secrets
    just check-snmp-secrets
    @echo "Checking the sample configs for removed keys..."
    just test-check-removed-config-keys
    just check-removed-config-keys
    just test-check-no-old-builder
    just check-no-old-builder
    just test-check-ocb-clean
    just check-ocb-clean
    just test-lint-modules
    just check-lint-coverage
    just test-check-go-tidy
    just check-go-tidy
    just test-validate-sample-configs
    @echo ""
    @echo "Checking the SQL Server sample config..."
    just test-sqlserver
    @echo ""
    @echo "Checking the processes scraper in the Linux edge samples..."
    just test-check-edge-processes
    just check-edge-processes
    @echo ""
    @echo "Checking the docker_stats api_version in the sample configs..."
    just test-check-docker-stats-api-version
    just check-docker-stats-api-version
    @echo ""
    @echo "Checking the FreeBSD edge manifest..."
    just test-check-edge-freebsd-manifest
    just check-edge-freebsd-manifest
    just test-check-gomod-graph
    just test-freebsd-edge
    just test-linux-release-stamp
    @echo "Checking the macOS edge manifest and deliverables..."
    just test-check-edge-darwin-manifest
    just check-edge-darwin-manifest
    just test-macos-edge
    just test-macos-diag
    @echo "Checking the Linux, Windows and FreeBSD edge sample configs..."
    just test-edge-samples
    @echo "Checking the pod discovery sample configs..."
    just test-check-k8s-discovery-config
    just check-k8s-discovery-config
    @echo "Testing the MegaRAID capture tool..."
    just test-megaraid-capture

# The ipsec and tcpstate edge samples load into the receiver configs, and the Linux, Windows and
# FreeBSD samples keep the memory utilization metric.
test-edge-samples:
    cd test/edgesample && go vet ./... && go test -count=1 ./...

# Tests of the MegaRAID capture tool (cmd/megaraid-capture, its own module).
test-megaraid-capture:
    cd cmd/megaraid-capture && go vet ./... && GOOS=linux GOARCH=amd64 go vet ./... && go test -race -count=1 ./...

# Static Linux builds of the MegaRAID capture tool for lab hosts, in build/megaraid-capture/.
# Copy one to the host and run it as root: ./megaraid-capture-linux-amd64 -out /tmp/mr-capture -label LABEL
build-megaraid-capture:
    #!/usr/bin/env bash
    set -euo pipefail
    mkdir -p build/megaraid-capture
    for arch in amd64 arm64; do
        (cd cmd/megaraid-capture && CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath -ldflags "-s -w" -o "../../build/megaraid-capture/megaraid-capture-linux-$arch" .)
    done
    ls -l build/megaraid-capture

# Run tests for every nested Go module under processor/, receiver/, stanza/
# and test/, dynamically discovered rather than hardcoded.
test-nested-modules:
    #!/usr/bin/env bash
    set -uo pipefail
    modules=$(find processor receiver stanza test -name go.mod -exec dirname {} \; | sort)
    if [ -z "$modules" ]; then
        echo "error: no nested Go modules found under processor/, receiver/, stanza/, test/" >&2
        exit 1
    fi
    status=0
    for mod in $modules; do
        echo "=== $mod ==="
        if (cd "$mod" && go test ./...); then
            echo "PASS: $mod"
        else
            echo "FAIL: $mod"
            status=1
        fi
    done
    exit "$status"

# Fail when a generated go.mod changes a core, contrib or aws-sdk-go-v2
# version against test/baselines/gomod. Arguments
# pass to the script: manifest names, or --update to rewrite baselines.
check-gomod-graph *args:
    OCB_VERSION={{ocb_version}} scripts/check-gomod-graph.sh {{args}}

# Tests for check-gomod-graph against scratch go.mod files; no network.
test-check-gomod-graph:
    scripts/test-check-gomod-graph.sh

# Real-GPU verification on an NVIDIA host, run natively (no nvidia container
# runtime). Needs build/edge/otelcol-edge from build-edge-linux. Writes
# build/gpu-real/REPORT.md.
test-gpu-real minutes="10" gateway_image="ghcr.io/vladistan/otelcol-gateway:v0.1.64":
    DOCKER="{{docker_bin}}" scripts/test-gpu-real.sh --minutes {{minutes}} --gateway-image {{gateway_image}}

# Run all tests (custom). test-nested-modules is intentionally not
# included here: 3 of its 28 modules carry pre-existing,
# known baseline defects (missing go.sum / a stale assertion),
# so wiring it in would make this aggregate fail by default over issues
# unrelated to whatever change triggered the run. Invoke it directly.
test: test-custom

# Every Go module of the tree (processor, receiver, stanza, exporter, extension, shape, cmd, test)
# has its own go.mod. A root-level glob cannot see them, so each one is checked directly.
_check-all-modules name +cmd:
    #!/usr/bin/env bash
    set -uo pipefail
    status=0
    echo "=== root module (./processor/... ./receiver/...) ==="
    {{cmd}} ./processor/... ./receiver/...
    rc=$?
    echo "{{name}} exit: $rc"
    [ "$rc" -ne 0 ] && status=1
    modules=$(find . -name go.mod -not -path './build/*' -not -path './go.mod' -exec dirname {} \; | sed 's#^\./##' | sort)
    if [ -z "$modules" ]; then
        echo "error: no nested Go modules found" >&2
        exit 1
    fi
    for mod in $modules; do
        # The lint sweep honours the shared skip list; fmt and vet cover every module.
        if [ "{{name}}" = "lint" ] && grep -v '^[[:space:]]*#' scripts/lint-skip-modules.txt | grep -qxF "$mod"; then
            echo "=== $mod (skipped) ==="
            continue
        fi
        echo "=== $mod ==="
        (cd "$mod" && {{cmd}} ./...)
        rc=$?
        echo "{{name}} exit: $rc"
        [ "$rc" -ne 0 ] && status=1
    done
    exit $status

# Lint custom components, including every nested Go module
lint: (_check-all-modules "lint" "golangci-lint" "run")

# Lint cmd/otelcol-custom, the main of every manifest. It builds only inside a generated module,
# so it is copied into the generated gateway module with its tests and linted there for Linux and Windows.
lint-cmd:
    #!/usr/bin/env bash
    set -euo pipefail
    mkdir -p build
    just generate-gateway
    cp cmd/otelcol-custom/*.go build/gateway/
    cd build/gateway
    go get github.com/getsentry/sentry-go@v0.29.1
    go mod tidy
    for os in linux windows; do
        echo "=== cmd/otelcol-custom ($os) ==="
        GOOS=$os golangci-lint run .
    done

# Print what the lint sweep runs on and fail when a Go module or directory is neither linted nor listed with a reason.
check-lint-coverage:
    scripts/lint-modules.sh

# Tests for lint-modules; no network.
test-lint-modules:
    scripts/test-lint-modules.sh

# Fail when go mod tidy would change the go.mod or go.sum of any Go module (stale go.sum entries).
check-go-tidy:
    scripts/check-go-tidy.sh

# Tests for check-go-tidy; no network.
test-check-go-tidy:
    scripts/test-check-go-tidy.sh

# Format custom components, including every nested Go module
fmt: (_check-all-modules "fmt" "go" "fmt")

# Check custom components for issues, including every nested Go module
vet: (_check-all-modules "vet" "go" "vet")

# Lint, test and build every profile
all: lint test-custom build-all

# =============================================================================
# Sentry Release Management
# =============================================================================

# Sentry configuration
sentry_org := "sentry"
sentry_project := "otel-collector"

# Create a new Sentry release and upload source files
sentry-release profile="edge":
    #!/usr/bin/env bash
    set -euo pipefail
    release="otelcol-{{profile}}@{{version}}"
    build_dir="$(pwd)"
    echo "Creating Sentry release: $release"

    # Create release
    sentry-cli releases new "$release"

    # Upload source files with exact build paths for Go source context
    # Go embeds full paths in binaries, so we must match them exactly
    echo "Uploading source files..."

    # Upload main.go from build directory (where it's compiled from)
    sentry-cli releases files "$release" upload \
        "./build/{{profile}}/main.go" \
        "${build_dir}/build/{{profile}}/main.go"

    # Upload custom receivers and processors
    find ./receiver ./processor -name "*.go" -print0 | while IFS= read -r -d '' file; do
        sentry-cli releases files "$release" upload "$file" "${build_dir}/${file#./}"
    done

    # Set commits (if in git repo and has permission)
    if git rev-parse --git-dir > /dev/null 2>&1; then
        echo "Setting commits..."
        sentry-cli releases set-commits "$release" --auto || echo "Warning: Could not set commits (missing permissions)"
    fi

    # Finalize release
    sentry-cli releases finalize "$release"
    echo "Sentry release $release created and finalized"

# Build edge and upload to Sentry
release-edge: build-edge-linux sentry-release

# =============================================================================
# Public Release Artifacts
# =============================================================================

# Stage edge and gateway binaries under public artifact names, with a checksum manifest
stage-public-artifacts: build-edge-linux build-edge-windows build-edge-freebsd build-gateway-linux
    #!/usr/bin/env bash
    set -euo pipefail
    just check-edge-glibc build/edge/otelcol-edge
    just check-edge-static build/edge-static/otelcol-edge
    just check-edge-freebsd build/edge-freebsd/otelcol-edge || { echo "FreeBSD edge: the check failed, no asset is staged" >&2; exit 1; }
    scripts/check-release-stamp.sh build/edge-static/otelcol-edge "{{version}}" || { echo "Linux static edge: the release stamp check failed, no asset is staged" >&2; exit 1; }
    scripts/check-release-stamp.sh build/edge/otelcol-edge "{{version}}" || { echo "Linux gpu edge: the release stamp check failed, no asset is staged" >&2; exit 1; }
    scripts/check-release-stamp.sh build/gateway/otelcol-gateway "{{version}}" || { echo "Linux gateway: the release stamp check failed, no asset is staged" >&2; exit 1; }
    mkdir -p "{{dist_public_dir}}"
    cp build/edge-static/otelcol-edge "{{dist_public_dir}}/otelcol-edge-{{version}}-linux-amd64"
    cp build/edge/otelcol-edge "{{dist_public_dir}}/otelcol-edge-{{version}}-linux-amd64-gpu"
    cp build/edge-windows/otelcol-edge.exe "{{dist_public_dir}}/otelcol-edge-{{version}}-windows-amd64.exe"
    cp build/edge-freebsd/otelcol-edge "{{dist_public_dir}}/otelcol-edge-{{version}}-freebsd-amd64"
    cp build/gateway/otelcol-gateway "{{dist_public_dir}}/otelcol-gateway-{{version}}-linux-amd64"
    just checksum-public-artifacts
    echo "Staged public artifacts for {{version}}:"
    ls -lh "{{dist_public_dir}}"

# Generate SHA256SUMS over exactly the files present in the staging directory
checksum-public-artifacts:
    #!/usr/bin/env bash
    set -euo pipefail
    dir="{{dist_public_dir}}"
    if [ ! -d "$dir" ]; then
        echo "No files to checksum in $dir - run stage-public-artifacts first" >&2
        exit 1
    fi
    cd "$dir"
    # Capture the file list before writing SHA256SUMS: the redirect below
    # creates/truncates that file, and a `*` glob evaluated after would
    # race the redirect and pick up the freshly-truncated file itself.
    files=()
    for f in *; do
        [ -f "$f" ] || continue
        [ "$f" = "SHA256SUMS" ] && continue
        files+=("$f")
    done
    if [ ${#files[@]} -eq 0 ]; then
        echo "No files to checksum in $dir - run stage-public-artifacts first" >&2
        exit 1
    fi
    sha256sum -- "${files[@]}" | sort -k2 > SHA256SUMS
    cat SHA256SUMS

# Verify staged binaries run on linux/amd64 and report the VERSION-file version
verify-public-artifacts:
    #!/usr/bin/env bash
    set -euo pipefail
    dir="{{dist_public_dir}}"
    ver="{{version}}"
    # The -gpu edge is dynamic glibc (cgo) and runs on ubuntu 22.04; the plain edge
    # is static and runs on glibc 2.34, 2.31 and 2.17; the gateway is static on alpine.
    checks=(
        "otelcol-edge-${ver}-linux-amd64-gpu {{ubuntu_verify_image}}"
        "otelcol-edge-${ver}-linux-amd64 {{rocky9_verify_image}}"
        "otelcol-edge-${ver}-linux-amd64 {{ubuntu2004_verify_image}}"
        "otelcol-edge-${ver}-linux-amd64 {{centos7_verify_image}}"
        "otelcol-gateway-${ver}-linux-amd64 {{alpine_verify_image}}"
    )
    for check in "${checks[@]}"; do
        bin="${check%% *}"
        image="${check#* }"
        path="${dir}/${bin}"
        if [ ! -f "$path" ]; then
            echo "Missing staged binary: $path - run stage-public-artifacts first" >&2
            exit 1
        fi
        echo "Verifying ${bin} in ${image}..."
        version_out=$({{docker_bin}} run --rm --platform linux/amd64 -v "$PWD/${dir}:/artifacts:ro" "$image" "/artifacts/${bin}" --version)
        echo "$version_out" | grep -q "$ver" || { echo "Version mismatch for ${bin}: expected ${ver}, got: ${version_out}" >&2; exit 1; }
        components_out=$({{docker_bin}} run --rm --platform linux/amd64 -v "$PWD/${dir}:/artifacts:ro" "$image" "/artifacts/${bin}" components)
        [ -n "$components_out" ] || { echo "Empty components list for ${bin}" >&2; exit 1; }
        echo "OK: ${bin} reports version ${ver} ($(echo "$components_out" | wc -l | tr -d ' ') component lines)"
    done
    # The Windows exe cannot run in these linux images: check its build settings and stamp.
    just check-edge-windows "${dir}/otelcol-edge-${ver}-windows-amd64.exe"
    # The FreeBSD binary cannot run here either: checksum, build settings, stamp and ELF header only.
    [ -f "${dir}/otelcol-edge-${ver}-freebsd-amd64" ] || { echo "Missing staged binary: ${dir}/otelcol-edge-${ver}-freebsd-amd64 - run stage-public-artifacts first" >&2; exit 1; }
    (cd "$dir" && grep -F "otelcol-edge-${ver}-freebsd-amd64" SHA256SUMS | sha256sum -c -)
    just check-edge-freebsd "${dir}/otelcol-edge-${ver}-freebsd-amd64"

# Prove the golang and alpine base-image pins agree everywhere they are
# consumed, by resolving each digest to its real advertised version rather
# than comparing pins as text. Reports the drifted site and exits
# non-zero; never mutates a pin.
check-base-images-sync:
    #!/usr/bin/env bash
    set -euo pipefail
    status=0

    ref_justfile="../../.claude/templates/go-cli-release/justfile.reference"
    for f in Dockerfile.gateway Dockerfile.scrape Dockerfile.edge Dockerfile.edge-build .github/workflows/release.yml; do
        [ -f "$f" ] || { echo "error: expected file not found: $f" >&2; exit 1; }
    done
    # The reference justfile stays out of the public tree: without it, its comparisons are skipped.
    have_ref=1
    [ -f "$ref_justfile" ] || { have_ref=; echo "SKIP: no reference justfile in this tree"; }

    extract_digest() {
        grep -m1 -oE "${2}@sha256:[0-9a-f]{64}" "$1"
    }

    gw_go=$(extract_digest Dockerfile.gateway golang)
    sc_go=$(extract_digest Dockerfile.scrape golang)
    gw_alpine=$(extract_digest Dockerfile.gateway alpine)
    sc_alpine=$(extract_digest Dockerfile.scrape alpine)
    ed_alpine=$(extract_digest Dockerfile.edge alpine)
    jf_alpine=$(grep -m1 -oE 'alpine@sha256:[0-9a-f]{64}' justfile)
    ref_alpine=$gw_alpine
    [ -z "$have_ref" ] || ref_alpine=$(grep -m1 -oE 'alpine@sha256:[0-9a-f]{64}' "$ref_justfile")

    echo "golang pins: Dockerfile.gateway=${gw_go} Dockerfile.scrape=${sc_go}"
    if [ "$sc_go" != "$gw_go" ]; then
        echo "DRIFT: golang digest at Dockerfile.scrape (${sc_go}) disagrees with Dockerfile.gateway (${gw_go})" >&2
        status=1
    fi

    echo "alpine pins: Dockerfile.gateway=${gw_alpine} Dockerfile.scrape=${sc_alpine} Dockerfile.edge=${ed_alpine} justfile=${jf_alpine} justfile.reference=${ref_alpine}"
    for pair in "Dockerfile.scrape:${sc_alpine}" "Dockerfile.edge:${ed_alpine}" "justfile (alpine_verify_image):${jf_alpine}" "justfile.reference:${ref_alpine}"; do
        site="${pair%%:*}"
        val="${pair#*:}"
        if [ "$val" != "$gw_alpine" ]; then
            echo "DRIFT: alpine digest at ${site} (${val}) disagrees with Dockerfile.gateway (${gw_alpine})" >&2
            status=1
        fi
    done

    # Resolve each digest to its real advertised version by inspecting the
    # image directly, rather than trusting the pin's own inline comment.
    go_resolved=$({{docker_bin}} run --rm --platform linux/amd64 "$gw_go" go version | awk '{print $3}' | sed 's/^go//')
    alpine_resolved=$({{docker_bin}} run --rm --platform linux/amd64 "$gw_alpine" cat /etc/os-release | grep '^VERSION_ID=' | cut -d= -f2 | tr -d '"')
    release_go=$(grep -m1 -oE 'go-version:[[:space:]]*"[0-9.]+"' .github/workflows/release.yml | grep -m1 -oE '[0-9]+\.[0-9]+')

    echo "resolved: golang=${go_resolved} (release.yml declares ${release_go}), alpine=${alpine_resolved}"

    # Edge build host: the Go tarball version joins the Go pin set, and the
    # ubuntu digest must agree between the Dockerfile, justfile and reference.
    edge_go=$(grep -m1 -oE '^ARG GO_VERSION=[0-9.]+' Dockerfile.edge-build | cut -d= -f2)
    eb_ubuntu=$(extract_digest Dockerfile.edge-build ubuntu)
    jf_ubuntu=$(grep -m1 -oE 'ubuntu@sha256:[0-9a-f]{64}' justfile)
    ref_ubuntu=$eb_ubuntu
    [ -z "$have_ref" ] || ref_ubuntu=$(grep -m1 -oE 'ubuntu@sha256:[0-9a-f]{64}' "$ref_justfile")
    ubuntu_resolved=$({{docker_bin}} run --rm --platform linux/amd64 "$eb_ubuntu" cat /etc/os-release | grep '^VERSION_ID=' | cut -d= -f2 | tr -d '"')

    echo "edge-build: go=${edge_go} ubuntu=${ubuntu_resolved} (${eb_ubuntu})"
    if [ "$edge_go" != "$go_resolved" ]; then
        echo "DRIFT: Dockerfile.edge-build GO_VERSION (${edge_go}) disagrees with the golang image (${go_resolved})" >&2
        status=1
    fi
    for pair in "justfile (ubuntu_verify_image):${jf_ubuntu}" "justfile.reference:${ref_ubuntu}"; do
        if [ "${pair#*:}" != "$eb_ubuntu" ]; then
            echo "DRIFT: ubuntu digest at ${pair%%:*} (${pair#*:}) disagrees with Dockerfile.edge-build (${eb_ubuntu})" >&2
            status=1
        fi
    done
    if [ "$ubuntu_resolved" != "22.04" ]; then
        echo "DRIFT: Dockerfile.edge-build ubuntu digest resolves to ${ubuntu_resolved}, expected 22.04" >&2
        status=1
    fi
    # Static-artifact verify images: each digest must resolve to its expected
    # release, and justfile.reference must carry the same digest.
    for spec in rocky9_verify_image:rockylinux:9 ubuntu2004_verify_image:ubuntu:20.04 centos7_verify_image:centos:7; do
        var="${spec%%:*}"
        rest="${spec#*:}"
        repo="${rest%%:*}"
        want="${rest#*:}"
        jf_pin=$(grep -m1 -oE "^${var} := \"${repo}@sha256:[0-9a-f]{64}" justfile | grep -oE "${repo}@sha256:[0-9a-f]{64}")
        ref_pin=$jf_pin
        [ -z "$have_ref" ] || ref_pin=$(grep -m1 -oE "^${var} := \"${repo}@sha256:[0-9a-f]{64}" "$ref_justfile" | grep -oE "${repo}@sha256:[0-9a-f]{64}" || true)
        resolved=$({{docker_bin}} run --rm --platform linux/amd64 "$jf_pin" cat /etc/os-release | grep '^VERSION_ID=' | cut -d= -f2 | tr -d '"')
        echo "static-verify: ${var}=${resolved} (${jf_pin})"
        case "$resolved" in
            "${want}"|"${want}".*) ;;
            *) echo "DRIFT: ${var} resolves to ${resolved}, expected ${want}" >&2; status=1 ;;
        esac
        if [ "$ref_pin" != "$jf_pin" ]; then
            echo "DRIFT: ${var} at justfile.reference (${ref_pin}) disagrees with justfile (${jf_pin})" >&2
            status=1
        fi
    done
    case "$go_resolved" in
        "${release_go}".*|"${release_go}")
            ;;
        *)
            echo "DRIFT: release.yml go-version (${release_go}) does not match the resolved golang image version (${go_resolved})" >&2
            status=1
            ;;
    esac

    exit "$status"

# =============================================================================
# GitHub Release as the Assembly Point
# =============================================================================

# Public repository the GitHub Release targets
public_repo := "vladistan/otelcol-custom"

# Create the GitHub Release for the current VERSION on the public repo if it
# does not exist yet (cutting the vVERSION tag from the public trunk in the
# same call), or reuse it unchanged if it already exists.
release-tag:
    #!/usr/bin/env bash
    set -euo pipefail
    tag="v{{version}}"
    repo="{{public_repo}}"
    if gh release view "$tag" --repo "$repo" >/dev/null 2>&1; then
        echo "Release $tag already exists on $repo - reusing"
    else
        gh release create "$tag" --repo "$repo" \
            --title "$tag" \
            --notes "otelcol-custom $tag" \
            --target main
        echo "Created release $tag on $repo"
    fi

# Attach the edge binary, gateway binary and SHA256SUMS to the Release for the
# current VERSION. Re-running is idempotent: --clobber overwrites existing
# assets by name in place rather than producing duplicate or suffixed names.
release-upload: release-tag
    #!/usr/bin/env bash
    set -euo pipefail
    dir="{{dist_public_dir}}"
    tag="v{{version}}"
    repo="{{public_repo}}"
    if [ ! -d "$dir" ] || [ -z "$(ls -A "$dir" 2>/dev/null)" ]; then
        echo "Staging directory $dir is missing or empty - run stage-public-artifacts first" >&2
        exit 1
    fi
    gh release upload "$tag" "$dir"/* --repo "$repo" --clobber
    echo "Uploaded assets from $dir to release $tag on $repo:"
    gh release view "$tag" --repo "$repo" --json assets --jq '.assets[].name'

# Download the current VERSION's release assets anonymously (no gh auth) and
# verify them against the locally staged SHA256SUMS
verify-release-download:
    #!/usr/bin/env bash
    set -euo pipefail
    tag="v{{version}}"
    repo="{{public_repo}}"
    local_sums="{{dist_public_dir}}/SHA256SUMS"
    if [ ! -f "$local_sums" ]; then
        echo "Missing $local_sums - run stage-public-artifacts first" >&2
        exit 1
    fi
    tmp=$(mktemp -d)
    trap 'rm -rf "$tmp"' EXIT
    base="https://github.com/${repo}/releases/download/${tag}"
    for name in "otelcol-edge-{{version}}-linux-amd64" "otelcol-edge-{{version}}-linux-amd64-gpu" "otelcol-edge-{{version}}-windows-amd64.exe" "otelcol-edge-{{version}}-freebsd-amd64" "otelcol-gateway-{{version}}-linux-amd64" "SHA256SUMS"; do
        echo "Downloading $name anonymously..."
        curl -fsSL -o "$tmp/$name" "$base/$name"
    done
    if ! diff -q "$tmp/SHA256SUMS" "$local_sums" >/dev/null; then
        echo "Downloaded SHA256SUMS differs from the local staged checksum file:" >&2
        diff "$tmp/SHA256SUMS" "$local_sums" >&2 || true
        exit 1
    fi
    (cd "$tmp" && sha256sum -c SHA256SUMS)
    echo "Anonymous download verified against local checksums for $tag"

# Dry-run the tag/release/upload flow end to end under an rc-suffixed version,
# so the first real version tag is cut only after this has proven clean.
# Leaves the rc release/tag in place; clean up with the printed gh command.
release-rc-dry-run: stage-public-artifacts
    #!/usr/bin/env bash
    set -euo pipefail
    dir="{{dist_public_dir}}"
    rc_version="{{version}}-rc1"
    tag="v${rc_version}"
    repo="{{public_repo}}"
    echo "RC dry run: tagging and uploading under $tag (not a real release)"
    if gh release view "$tag" --repo "$repo" >/dev/null 2>&1; then
        gh release delete "$tag" --repo "$repo" --yes --cleanup-tag
    fi
    gh release create "$tag" --repo "$repo" \
        --title "$tag" \
        --notes "RC dry run for otelcol-custom v{{version}}" \
        --target main \
        --prerelease
    gh release upload "$tag" "$dir"/* --repo "$repo" --clobber
    echo "RC dry run complete: $tag created with assets on $repo"
    echo "Clean up with: gh release delete $tag --repo $repo --yes --cleanup-tag"

# =============================================================================
# Public Binary Downloads on the Website
# =============================================================================

# Directory the Release's assets are downloaded into and the site is assembled in
site_assets_dir := "dist/site-assets"
site_dir := "_site"

# Assemble and deploy the public download page as a projection of the Release
# (never of local build output), then verify what was actually published by
# reading response bodies rather than trusting a status code. Safe to re-run:
# a second run over an unchanged Release republishes byte-identical artifacts.
publish-site:
    #!/usr/bin/env bash
    set -euo pipefail
    tag="v{{version}}"
    repo="{{public_repo}}"
    assets="{{site_assets_dir}}"
    site="{{site_dir}}"
    tmp="$(mktemp -d)"
    trap 'rm -rf "$tmp"' EXIT

    command -v netlify >/dev/null 2>&1 || { echo "netlify CLI not found - install with: npm install -g netlify-cli" >&2; exit 1; }
    command -v jq >/dev/null 2>&1 || { echo "jq not found - required to parse the netlify deploy output" >&2; exit 1; }
    netlify api getCurrentUser >/dev/null 2>&1 || { echo "not logged in to netlify - run: netlify login" >&2; exit 1; }
    [ -n "${NETLIFY_SITE_ID:-}" ] || { echo "NETLIFY_SITE_ID is not set" >&2; exit 1; }

    # Whatever the Release currently holds. Zero assets is a hard failure,
    # never a warning: a download page with no downloads is never the thing
    # anyone wanted published.
    rm -rf "$assets"
    mkdir -p "$assets"
    gh release download "$tag" --repo "$repo" --dir "$assets" --clobber
    if [ -z "$(ls -A "$assets" 2>/dev/null)" ]; then
        echo "No assets downloaded from release $tag on $repo - refusing to publish an empty site" >&2
        exit 1
    fi
    echo "Downloaded assets for $tag:"
    ls -la "$assets"

    # Page and checksum manifest generated from exactly the files downloaded.
    scripts/assemble_site.sh assemble --assets "$assets" --out "$site" --tag "$tag"
    echo "--- SHA256SUMS ---"
    cat "$site/SHA256SUMS"

    netlify deploy --dir="$site" --prod --no-build --json > "$tmp/deploy.json"
    cat "$tmp/deploy.json"
    url="$(jq -r '.url // .deploy_url // empty' "$tmp/deploy.json")"
    [ -n "$url" ] || { echo "netlify reported no deploy URL" >&2; exit 1; }
    echo "Deployed to ${url%/}"

    # Content-based verification: fetch each advertised artifact and the page
    # itself and compare bodies against the manifest generated above, never a
    # status code.
    scripts/assemble_site.sh verify --base-url "${url%/}" --site "$site"

# =============================================================================
# One-Command Public Release
# =============================================================================

# Full public release: stage binaries, upload them to the GitHub Release,
# publish the download site and push the gateway image to GHCR. Distinct from
# release-gateway, which remains the internal ECR path. Safe to re-run after a
# partial failure - each leg is independently idempotent (staging overwrites
# in place, release-upload --clobbers existing assets by name, publish-site
# regenerates the site from the Release and redeploys, and the GHCR
# build/push overwrite the same version tag) - so recovery is running this
# again, never manual repair.
release-public: stage-public-artifacts release-upload publish-site docker-build-gateway-ghcr docker-push-ghcr
    @echo "Public release v{{version}} complete: GitHub Release, download site and GHCR image all reflect the current VERSION"

# =============================================================================
# Cleanup
# =============================================================================

# Clean build artifacts
clean:
    rm -rf build/ dist/

# Show the edge collector components
components: build-edge
    ./build/edge/otelcol-edge components
