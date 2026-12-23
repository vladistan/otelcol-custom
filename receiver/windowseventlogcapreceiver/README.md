# Windows Event Log receiver with a log limiter (`windows_event_log`)

Runs the contrib `windowseventlogreceiver` (v0.166.0) unchanged and limits the Error
records its own logger writes. Part of the Windows `otelcol-edge` build only. On other
systems the upstream factory fails at startup, as upstream does.

## Why

When a subscribed channel disappears, the contrib input logs `Failed to read events
from subscription` at Error level on every poll (1 s). One host sent about 80,000 such
events to Sentry (OTEL-COLLECTOR-37).

## Behavior

- Component type is upstream's primary type `windows_event_log`, taken from the upstream
  factory, with the deprecated alias `windowseventlog` registered as upstream does. Every
  config in this repository uses `windows_event_log`. `Config` is the upstream
  `WindowsLogConfig`. Configs, the default config and the `file_storage` bookmark keys
  (`receiver_<type>_<name>`, built from the receiver id in the config) stay as they were.
- The key of an Error record is its message, the text of its `error` field and its
  `channel` field (fields added with `With` count too).
- The first record of a key passes. Repeats within 5 minutes are dropped and counted.
  The first record after the window passes with the int field `suppressed`, the count
  dropped, and starts a new window. A record that follows an empty window has no field.
- Records of any other level pass unchanged. Every Error record is limited, not only
  `Failed to read events from subscription`: the remote-session, subscription-close and
  bookmark Errors are limited too.
- The window is fixed at 5 minutes; each receiver instance has its own counts.

## Build

`builder-edge-windows.yaml` lists this module and its `replaces` entry; it does not list
the contrib `windowseventlogreceiver` gomod. The module requires the contrib
receiver, so the build still compiles it. `scripts/check-edge-windows-manifest.sh` fails
if the contrib gomod is listed beside the wrapper.

## Tests

`go test ./internal/logcap/` runs on any OS with a fake clock. The factory test
compiles the contrib receiver and its stanza dependencies.
