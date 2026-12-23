# macOS edge recipes. The binary is built natively on a Mac (darwin/amd64, CGO
# on): the unified log receiver builds only for darwin and the thermal receiver
# reads the SMC through IOKit. Nothing here installs or loads the binary.

edge_darwin_dir := "build/edge-darwin"
edge_darwin_bin := edge_darwin_dir + "/otelcol-edge"

# Build the macOS edge (darwin/amd64, CGO on) on this Mac. The entrypoint files
# replace the OCB output, as in build-edge-freebsd.
build-edge-darwin:
    #!/usr/bin/env bash
    set -euo pipefail
    trap 'echo "macOS edge: a step failed (see above)" >&2' ERR
    [ "$(uname -s)" = Darwin ] || { echo "macOS edge: build it on a Mac (the unified log receiver builds only for darwin)" >&2; exit 1; }
    echo "Building otelcol-edge {{version}} for darwin/amd64..."
    mkdir -p {{edge_darwin_dir}}
    export CGO_ENABLED=1 GOFLAGS=-buildvcs=false
    [ ! -d {{edge_darwin_dir}} ] || find {{edge_darwin_dir}} -maxdepth 1 -name '*.go' -delete
    go run go.opentelemetry.io/collector/cmd/builder@v{{ocb_version}} --config builder-edge-darwin.yaml
    cp cmd/otelcol-custom/main.go cmd/otelcol-custom/svcwrapper.go cmd/otelcol-custom/optional.go {{edge_darwin_dir}}/
    cd {{edge_darwin_dir}}
    go get github.com/getsentry/sentry-go@v0.29.1
    go mod tidy
    GOOS=darwin GOARCH=amd64 go build -trimpath -buildvcs=false -tags "release_{{version}},commit_{{commit}}" \
        -ldflags "{{base_ldflags}} -X main.serviceName=otelcol-edge" \
        -o otelcol-edge .
    echo "Binary size:"
    ls -lh otelcol-edge

# Fail unless the binary is a CGO-on darwin/amd64 build stamped with VERSION and
# its `components` output has the macOS receivers and none of the Linux-only
# ones. The binary is not run beyond `--version` and `components`.
check-edge-darwin binary=edge_darwin_bin:
    scripts/check-edge-darwin.sh "{{binary}}" "{{version}}"

# Fail unless builder-edge-darwin.yaml lists exactly the allowed components.
check-edge-darwin-manifest:
    scripts/check-edge-darwin-manifest.sh

# Tests for check-edge-darwin-manifest; no network.
test-check-edge-darwin-manifest:
    scripts/test-check-edge-darwin-manifest.sh

# Plist, launcher, log rotation, install note, recipes and docs of the macOS edge;
# installs and starts nothing, no network.
test-macos-edge:
    scripts/test-macos-edge.sh
    scripts/test-edge-launch-rotate.sh

# Real filelog reader on invented crash reports: one record per file, a half-written
# file waits, a rewrite gives one new record, an unreadable folder is skipped.
test-macos-diag:
    cd test/macosdiag && go vet ./... && go test -count=1 ./...
