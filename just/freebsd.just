# FreeBSD edge recipes. The binary is cross-built on Linux and never started
# here; the checks read its build settings and ELF header.

edge_freebsd_dir := "build/edge-freebsd"
edge_freebsd_bin := edge_freebsd_dir + "/otelcol-edge"
# Same depth as edge_freebsd_dir: the manifest's replace paths are relative.
validate_freebsd_dir := "build/validate-freebsd"

# Build the FreeBSD edge (freebsd/amd64, CGO off) in the edge build container.
# Same mount and stamps as build-edge-windows; the entrypoint files replace the
# OCB output.
build-edge-freebsd: build-edge-image
    #!/usr/bin/env bash
    set -euo pipefail
    trap 'echo "FreeBSD edge: a step failed (see above); the release stops until it passes" >&2' ERR
    echo "Building otelcol-edge {{version}} for freebsd/amd64..."
    mkdir -p {{edge_freebsd_dir}}
    {{docker_bin}} run --rm -i --platform linux/amd64 \
        -u "$(id -u):$(id -g)" -e HOME=/tmp -e GOCACHE=/tmp/gocache -e GOFLAGS=-buildvcs=false \
        -v "$PWD:$PWD" -w "$PWD" -v {{edge_gomod_volume}}:/go/pkg/mod \
        {{edge_build_image}} bash -euo pipefail -s <<'EOF'
    export CGO_ENABLED=0
    [ ! -d {{edge_freebsd_dir}} ] || find {{edge_freebsd_dir}} -maxdepth 1 -name '*.go' -delete
    go run go.opentelemetry.io/collector/cmd/builder@v{{ocb_version}} --config builder-edge-freebsd.yaml
    cp cmd/otelcol-custom/main.go cmd/otelcol-custom/svcwrapper.go cmd/otelcol-custom/optional.go {{edge_freebsd_dir}}/
    cd {{edge_freebsd_dir}}
    go get github.com/getsentry/sentry-go@v0.29.1
    go mod tidy
    GOOS=freebsd GOARCH=amd64 go build -trimpath -buildvcs=false -tags "release_{{version}},commit_{{commit}}" \
        -ldflags "{{base_ldflags}} -X main.serviceName=otelcol-edge" \
        -o otelcol-edge .
    EOF
    echo "Binary size:"
    ls -lh {{edge_freebsd_bin}}

# Fail unless the binary is a CGO-off freebsd/amd64 build stamped with VERSION
# (the release_<VERSION> build tag; -trimpath hides -ldflags from the build info)
# and `file` reports a static FreeBSD ELF. The binary is not run.
check-edge-freebsd binary=edge_freebsd_bin:
    #!/usr/bin/env bash
    set -euo pipefail
    trap 'echo "FreeBSD edge: a step failed (see above); the release stops until it passes" >&2' ERR
    bin="{{binary}}"
    [ -f "$bin" ] || { echo "Missing binary: $bin" >&2; exit 1; }
    info=$(go version -m "$bin")
    for want in GOOS=freebsd GOARCH=amd64 CGO_ENABLED=0; do
        printf '%s\n' "$info" | grep -Eq "build[[:space:]]+${want}\$" \
            || { echo "FAIL: $bin lacks build setting $want" >&2; exit 1; }
    done
    scripts/check-release-stamp.sh "$bin" "{{version}}" "{{commit}}"
    kind=$(file -b "$bin")
    echo "file: $kind"
    for want in "ELF 64-bit LSB executable" "x86-64" "FreeBSD" "statically linked"; do
        case "$kind" in
            *"$want"*) ;;
            *) echo "FAIL: $bin is not a static FreeBSD ELF (missing: $want)" >&2; exit 1 ;;
        esac
    done
    echo "OK: $bin is a static freebsd/amd64 ELF, CGO off, version {{version}}; not run"

# GOOS=freebsd go vet on every custom module the FreeBSD manifest replaces.
vet-edge-freebsd:
    #!/usr/bin/env bash
    set -euo pipefail
    trap 'echo "FreeBSD edge: a step failed (see above); the release stops until it passes" >&2' ERR
    mapfile -t dirs < <(sed -nE 's#^[[:space:]]*-[[:space:]]+github\.com/vladistan/otelcol-custom/[^[:space:]]+[[:space:]]+=>[[:space:]]+\.\./\.\./([^[:space:]]+).*#\1#p' builder-edge-freebsd.yaml)
    [ "${#dirs[@]}" -gt 0 ] || { echo "No custom modules found in builder-edge-freebsd.yaml" >&2; exit 1; }
    for d in "${dirs[@]}"; do
        echo "GOOS=freebsd go vet $d"
        GOOS=freebsd GOARCH=amd64 CGO_ENABLED=0 go -C "$d" vet ./...
    done
    echo "OK: ${#dirs[@]} custom modules vet clean for freebsd/amd64"

# Build the FreeBSD manifest for linux/amd64 in the edge build container and run
# `validate` on a config. `smart` can only be created on Linux and FreeBSD; the
# FreeBSD binary is not started. Builds apart from the release binary.
validate-edge-freebsd-config config="test/configs/truenas-core-edge.yaml": build-edge-image
    #!/usr/bin/env bash
    set -euo pipefail
    [ -f "{{config}}" ] || { echo "Missing config: {{config}}" >&2; exit 1; }
    config="$(cd -- "$(dirname -- "{{config}}")" && pwd -P)/$(basename -- "{{config}}")"
    mkdir -p {{validate_freebsd_dir}}
    manifest={{validate_freebsd_dir}}.yaml
    sed 's#output_path: ./{{edge_freebsd_dir}}$#output_path: ./{{validate_freebsd_dir}}#' builder-edge-freebsd.yaml > "$manifest"
    grep -q 'output_path: ./{{validate_freebsd_dir}}$' "$manifest" || { echo "FAIL: output_path not replaced in $manifest" >&2; exit 1; }
    {{docker_bin}} run --rm -i --platform linux/amd64 \
        -u "$(id -u):$(id -g)" -e HOME=/tmp -e GOCACHE=/tmp/gocache -e GOFLAGS=-buildvcs=false \
        -e CONFIG=/tmp/validate.yaml -v "$config:/tmp/validate.yaml:ro" \
        -v "$PWD:$PWD" -w "$PWD" -v {{edge_gomod_volume}}:/go/pkg/mod \
        {{edge_build_image}} bash -euo pipefail -s <<'EOF'
    export CGO_ENABLED=0
    [ ! -d {{validate_freebsd_dir}} ] || find {{validate_freebsd_dir}} -maxdepth 1 -name '*.go' -delete
    go run go.opentelemetry.io/collector/cmd/builder@v{{ocb_version}} --config {{validate_freebsd_dir}}.yaml
    cp cmd/otelcol-custom/main.go cmd/otelcol-custom/svcwrapper.go cmd/otelcol-custom/optional.go {{validate_freebsd_dir}}/
    cd {{validate_freebsd_dir}}
    go get github.com/getsentry/sentry-go@v0.29.1
    go mod tidy
    go build -trimpath -buildvcs=false -ldflags "{{base_ldflags}} -X main.serviceName=otelcol-edge" \
        -o otelcol-edge-linux .
    OTELCOL_CUSTOM_DISABLE_TELEMETRY=1 ./otelcol-edge-linux validate --config="$CONFIG"
    ./otelcol-edge-linux components | grep -q 'name: smart$' || { echo "FAIL: no smart component" >&2; exit 1; }
    EOF
    echo "OK: {{config}} validates"

# Fail unless builder-edge-freebsd.yaml differs from builder-edge-static.yaml
# only by the allowed list in the script.
check-edge-freebsd-manifest:
    scripts/check-edge-freebsd-manifest.sh

# Tests for check-edge-freebsd-manifest; no network.
test-check-edge-freebsd-manifest:
    scripts/test-check-edge-freebsd-manifest.sh

# Reference config, release wiring, build check and docs of the FreeBSD edge;
# starts no binary, no network.
test-freebsd-edge:
    scripts/test-freebsd-edge.sh
