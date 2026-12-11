# macOS edge

<!-- cspell:ignore macos launchd launchctl plist ips macosunifiedlogging TCAD TCXC PCPT PCPC PCPR xcpm -->

The macOS edge, `otelcol-edge`, is a `darwin/amd64` build with CGO on: the thermal receiver reads the SMC through IOKit, so the build needs the Xcode command line tools. It reads these things on a Mac:

| Source | Receiver | `log.source` |
|---|---|---|
| Crash reports (`.ips`, `.crash`, `.diag`, `.panic`) | `filelog`, one record per report file | `macos.diag` |
| The unified log, faults, errors and the crash reporter | `macos_log_stream` | `macos.unified` |
| Host metrics | `host_metrics` | none |
| Memory pressure | `macmempressure` | none |
| Boot time and previous shutdown cause, once at start | `macboot` | `macos.boot` |
| Heartbeat and collector start time | `heartbeat` | none |
| TCP sockets by state, ephemeral port use | `tcpstate` | none |
| Fan speed, CPU temperature and power, thermal level | `macthermal` | none |

The release build does not exist yet: build it on a Mac with `just build-edge-darwin` (output `build/edge-darwin/otelcol-edge`), then `just check-edge-darwin`. The check reads the build settings and the `components` list and starts nothing. Run `otelcol-edge validate --config=test/configs/macos-edge.yaml` before the first start.

## What is in the build

`builder-edge-darwin.yaml` lists only components that build on macOS: the contrib `hostmetrics` and `filelog` receivers, the local `macos_log_stream`, `macmempressure`, `macboot`, `heartbeat`, `tcpstate` and `macthermal` receivers, the platform-neutral processors (`resourcedetection`, `resource`, `transform`, `filter`, `attributes`, `logshape`, `sourcetag`, `logrecombine`, `normalizedload`, `resourceversion`), the `otlp` and `otlphttp` exporters, `healthcheck` and `filestorage`. None of the Linux-only receivers (`psi`, `ethtool`, `smart`, `hwmon`, `ksm`, `zfskstat`, `ipsec`, `ipmi`, `iscsi`, `megaraid`, `pve`, `gpu`, `journald`) is in it. `scripts/check-edge-darwin-manifest.sh` keeps the list exact.

The `macos_log_stream` receiver is in development. It runs the `/usr/bin/log` command, so a macOS update can stop it. The crash reports and the host metrics do not depend on it. It replaces the contrib `macosunifiedlogging` receiver, which started a new `log show` at every poll.

## Crash reports

The sample reads `*.ips`, `*.diag`, `*.panic` and `*.crash` in `/Library/Logs/DiagnosticReports` and in `/Users/*/Library/Logs/DiagnosticReports`. The `~/Library/Logs/DiagnosticReports` of the requirement means the folder of every user under `/Users`: the daemon runs as root and has no home folder of its own.

A report file is one record. The multiline pattern never matches, so the receiver holds the text of a file until it has been quiet for `force_flush_period` (5 s); a file that is still being written is not sent half way, and a file written for longer than 5 s without a pause would be. A report rewritten in place with new content gives one new record; a poll does not send a file again. A report larger than `max_log_size` (4 MiB) is split.

`sourcetag` gives the record `log.source` `macos.diag` through a `file_paths` row with only `log_source`. `logshape` with the `macosdiag` branch shapes it: the Body is a short summary such as `ExampleApp bug_type 309, macOS 14.5 (23F79), 2026-11-30 10:15:02.00 -0500: EXC_BAD_ACCESS (SIGSEGV)`, the report text stays in `log.record.original` up to `macosdiag.original_max_bytes` (16384), and the record time is the report time. The sample config also reads `/Library/Logs/DiagnosticReports/ProxiedDevice-Bridge/*.ips`, where the Bridge OS side of a Mac writes its panic reports; the brace glob of the other includes does not descend into it. Any `.ips` report with a `macOSPanicString` also gets `macos.panic.summary` (the first line, up to `macosdiag.panic_summary_max_bytes`, 256), `macos.panic.cpu` and `macos.panic.kind` (a known panic only). A Bridge OS report without a usable panic string is left unchanged and counted in `otelcol_logshape_parse_failed`. See [log shaping](log-shaping.md).

## Memory pressure

The `macmempressure` receiver reads two sysctl values every `collection_interval` (default 60 s) and emits two gauges. It needs no root and runs no external command.

| Metric | Unit | Sysctl | Value |
|---|---|---|---|
| `system.memory.pressure.level` | `1` | `kern.memorystatus_vm_pressure_level` | The raw level: 1, 2 or 4 |
| `system.memory.available.percent` | `%` | `kern.memorystatus_level` | Available memory, 0 to 100 |

`system.memory.pressure.level` has the attribute `state`: `normal` for 1, `warning` for 2, `critical` for 4 and `unknown` for any other value, which keeps its raw value. A sysctl that cannot be read gives no point for its metric and one `WARN` in the collector log; the warning repeats only after a good read.

The sample turns `system.memory.utilization` of the `host_metrics` memory scraper off. macOS reports it from a counter that does not match memory pressure. Use `system.memory.available.percent` for the free share and `system.memory.pressure.level` to alert; this applies to the Mac only.

## Boot record

The `macboot` receiver reads the boot time and the cause of the previous shutdown once, when the collector starts. It writes one log record and one gauge, and nothing again until the next start. It has no settings. The metrics and the logs pipeline share one read; a pipeline that is not configured is skipped. Start does not wait for the read.

| Signal | Kind | Unit or key | Source |
|---|---|---|---|
| `system.boot.time` | metric | `s` | `kern.boottime` |
| `macos.boot` | log | `log.source` | `log show --last boot` |

`system.boot.time` is a gauge with no attributes: the boot time as Unix seconds. The log record has severity `INFO`, the attributes `macos.boot.time` (RFC 3339, UTC) and `macos.boot.shutdown_cause` (the integer the kernel logged, which can be negative), and a Body such as `macOS booted at 2026-12-01T08:00:00Z, previous shutdown cause 5`.

The cause comes from `/usr/bin/log show --last boot --style compact` filtered for `Previous shutdown cause`; the command needs no root and times out after 20 s. A cause that cannot be read gives a record without `macos.boot.shutdown_cause` and one `WARN`. A boot time that cannot be read gives no gauge and one `WARN`; the record then has the cause only. When neither can be read, nothing is written.

## Per-process metrics

The `host_metrics/process` receiver of the sample runs the `hostmetrics` process scraper for a short list of named processes every 60 s. The process scraper needs root: without it the other users' processes cannot be read, so the LaunchDaemon, which runs as root, is the place to run it.

| Metric | Unit | Series for each process |
|---|---|---|
| `process.cpu.time` | `s` | 2: the states `user` and `system` |
| `process.memory.usage` | `By` | 1 |
| `process.memory.virtual` | `By` | 1 |

The `include` list (`match_type: strict`) holds the names of the processes to follow, so the series count is the number of names times 4: the sample's eight names give 32 series, fewer than 50, and ten names are the most that stay under the bound. Edit the list for the processes that matter on the host. A name that matches several processes (a helper that runs many times) gives its series once for each one, so count those too. `mute_process_all_errors: true` keeps a process that cannot be read from logging an error every minute. `process.disk.io` is off: macOS gives no per-process disk counters and every process would fail to read.

## Heartbeat

The `heartbeat` receiver emits one gauge when it starts and then every `collection_interval` (default 60 s, at least 1 s). It reads nothing from the Mac. It lets a gap query tell a host that hung from a collector that stalled.

| Metric | Unit | Attribute | Value |
|---|---|---|---|
| `otelcol.edge.heartbeat` | `1` | `collector.start_time` | Always 1; the attribute is the time the collector started, RFC 3339 in UTC, the same on every point until the collector restarts |

How to read the series together with `system.uptime` of the same host:

- The host hangs or is off: the heartbeat and `system.uptime` both stop.
- Only the collector stalls: `system.uptime` of other collectors or sources may still rise, but the heartbeat stops.
- The collector restarts: `collector.start_time` changes while `system.uptime` goes on.

This query lists hosts whose latest heartbeat is older than 3 minutes. `system.uptime` comes from the `system` scraper of `host_metrics`; a host with a newer `system.uptime` point than its last heartbeat has a collector stall, and a host where both are old is hung or off:

```sql
SELECT HostName,
       maxIf(TimeUnix, MetricName = 'otelcol.edge.heartbeat') AS last_heartbeat,
       maxIf(TimeUnix, MetricName = 'system.uptime') AS last_uptime,
       if(last_uptime > last_heartbeat, 'collector stall', 'host hang or off') AS verdict
FROM otel.otel_metrics_gauge
WHERE MetricName IN ('otelcol.edge.heartbeat', 'system.uptime') AND TimeUnix > now() - INTERVAL 1 DAY
GROUP BY HostName
HAVING last_heartbeat < now() - INTERVAL 3 MINUTE
ORDER BY HostName
```

## Thermal

The `macthermal` receiver reads SMC keys through IOKit and one sysctl every `collection_interval` (default 15 s). It only reads, needs no root and runs no external command. The IOKit part builds with cgo, so the binary needs CGO on; without cgo the receiver cannot open the SMC and logs one `WARN`.

| Metric | Unit | Attributes | Source |
|---|---|---|---|
| `system.fan.speed` | `{rpm}` | `fan.index`, `fan.kind` (`actual`, `min`, `max`, `target`) | `F<n>Ac`, `F<n>Mn`, `F<n>Mx`, `F<n>Tg` for each fan up to `FNum` |
| `system.cpu.temperature` | `Cel` | `sensor` (`die`, `package`, `proximity`) | `die`: `TC0D`, then `TC0F`, then `TC0E`, then `TCXC`; `package`: `TCAD`; `proximity`: `TC0P`, a sensor near the CPU board that is not the CPU temperature |
| `system.cpu.package.power` | `W` | none | `PCPT`, then `PCPC`, then `PCPR` |
| `system.cpu.power` | `W` | none | `PC0R`, the CPU input rail (high side), which is not the package power |
| `system.thermal.level` | `1` | none | the sysctl in `thermal_level_sysctl`; 0 means heat does not limit the CPU and a higher value means a stronger limit, and the top of the scale is not confirmed |

The SMC key names come from the public Stats sensor table, checked against a key dump of a Mac Pro with a Xeon W CPU. A candidate list is tried in order and the first usable value wins. A key the model does not have, or a value that does not decode or lies outside a plausible range (a temperature at or below 0 or above 150, power below 0 or above 1000, a fan above 20000 rpm), gives no point and one count of `otelcol_macthermal_keys_missing` with the attribute `key`, which is the first key of the list. A missing key never fails a scrape or the start. A key that is not in the lists is unmapped: the receiver does not read it until a key dump of the model names it, so a Mac whose CPU keys differ shows no die temperature and a rising `otelcol_macthermal_keys_missing`.

An SMC service that cannot be opened, or a failed read, gives no point and one `WARN`; the receiver closes the connection and tries again at the next scrape. The warning repeats only after a good scrape.

The thermal level default is the sysctl `machdep.xcpm.cpu_thermal_level`. The sysctl `kern.cpu_thermal_level` is not present on the Intel Mac the keys were dumped from; set `thermal_level_sysctl` to read another name. A sysctl that cannot be read gives no point and one `WARN`.

On that Mac Pro the receiver gives the speeds of four fans, the proximity temperature, the CPU input rail power and the thermal level. The die temperature keys read as negative placeholders and no package temperature or package power key exists, so those three give no point there and the counter rises on every scrape. `macthermal` lists every key it reads in `receiver/macthermalreceiver/keys.go`; to list the keys of another model run the test `TestIOKitSMC_ListsTheKeys` with `MACTHERMAL_LIST_KEYS=1`.

The sample config sets `hostname_sources: [cname, os]` for `resource_detection`, so a Mac that answers to a short name and to a canonical name gives one `host.name`. Rows written before the change keep the form they had, and the collector does not rewrite them. To pin a name, set it with the `resource` processor from the environment instead.

## Unified log

The `macos_log_stream` receiver runs one `log stream --style ndjson --predicate <predicate>` child and keeps it running. It runs no other command. The sample predicate keeps faults, errors, the crash reporter subsystem and the `ReportCrash` process, and excludes known noise in a `NOT` clause with one source per line:

| Excluded | Match | Applies to |
|---|---|---|
| Sandbox reports on the log helper | message holds `Sandbox: logd_helper` | every process |
| Biome | subsystem starts `com.apple.Biome` | every process |
| iMessage agent stores | subsystem `com.apple.coredata`, or one that starts `com.apple.contacts` | `imagent` |
| Volume entry lookups | message holds `FileIDTreeGetAndLockVolumeEntryFromIndex` | every process |
| Policy driver calls | message starts `failed to call driver` | `syspolicyd` |
| Memory limit calls | message starts `memorystatus_control error` | `runningboardd` |
| Google Drive process records | message holds `Google Drive` | `runningboardd` |
| Time Machine volumes | message holds `/Volumes/.timemachine` | every process |
| Open layer transactions | message holds `uncommitted CATransaction` | every process |
| Volatile layer marks | message holds `markAllLayersVolatile` | every process |
| Policy receive failures | message holds `Receive failed` | `syspolicyd` |
| Setapp input handler | message holds `remove_input_handler` | `SetappAgent` |

An exclusion that applies to every process drops each fault, error or crash reporter record that matches, whatever wrote it.

To change the list, edit the lines of `predicate` in the config; each exclusion after the first starts a line with `OR`. The full log is too large to send.

| Option | Default | Meaning |
|---|---|---|
| `predicate` | faults, errors and the crash reporter, with no exclusions | filter given to `log`; it must not be empty |
| `max_log_age` | `1h` | how far back a backfill reads; `0` turns it off |
| `max_line_bytes` | `1048576` | a longer line is skipped; at least `1024` |
| `restart_min_delay` | `1s` | wait before the first restart of a lost child; it doubles each time |
| `restart_max_delay` | `60s` | longest wait; a child that ran this long resets the wait |
| `save_interval` | `5s` | least time between two saves of the resume time; `1s` to `60s`; a collector killed hard repeats at most this much |
| `max_saved_keys` | `2048` | event keys saved with the resume time, so a restart does not repeat them |
| `storage` | none | storage extension that keeps the time of the last event; the sample uses `file_storage` |

The sample config puts a `batch` processor (timeout `10s`, `send_batch_size` `512`) last in every pipeline, before the persistent exporter queue, so the queue is written once per batch and a record may wait up to 10 s. The target is 25 KB/s of logical writes to the queue and checkpoint files; it is a goal, not a limit, until it is measured. The measurement (item rate, bytes per transaction, and the share of queue and checkpoint writes) needs a running Mac with the installed collector and is not part of this change.

A record that the pipeline refuses is offered again, after 100 ms doubling to 5 s, and nothing more is read until it is taken; `log` may then drop messages. A record that the pipeline rejects as permanent is dropped with an `ERROR` line. A storage extension that cannot be read stops the start.

At start and at each restart the receiver also runs one `log show --start` backfill from the time of the last event, less 10 s, no older than `max_log_age`. The backfill starts once the stream has printed its first output, which shows that it is attached; after 10 s without one it runs anyway and runs again when the stream attaches. With no saved time there is no backfill, and a saved time that lies in the future is taken as now. A failed backfill is retried with the restart delays, and the saved time stays at the last event it delivered. The saved time never passes a record the pipeline has not taken.

Known limit: the backfill cannot recover a record that `log show` does not return, and the receiver gives no warning for it.

An event that both children deliver gives one record. The receiver knows it by `machTimestamp`, process id, thread id and message, because the two commands print different wall times for it. With the time it saves the keys of up to 2048 events of the last 20 s before it, so above about 100 events per second a restart can repeat some. While a `log show` keeps failing or has not finished, the saved time stays back and events delivered long after it have no saved key: a restart in that state can send them again, up to `max_log_age`. Above 200000 keys in memory new events get no key and can be delivered twice. None of these loses an event. The state is saved at most every 5 s, at once when a stream child ends, and at shutdown, so a collector that is killed hard can send the last seconds again.

At shutdown the receiver ends its children. A collector that is killed hard cannot: the children stay in its process group, so the plan relies on launchd ending the whole group (not yet checked on an installed service). Outside launchd a child of a killed collector lives until it next writes a line and finds no reader, which for a quiet predicate can be long; end it by hand.

The error of a failed `log` run carries the last 2 KiB of its stderr.

| Counter | Counts |
|---|---|
| `otelcol_macos_log_stream_lines` | lines read from both children |
| `otelcol_macos_log_stream_restarts` | restarts of the stream child |
| `otelcol_macos_log_stream_parse_failures` | skipped lines, by `reason`: `header` (the first line of `log stream`), `malformed`, `oversize` |
| `otelcol_macos_log_stream_dropped_notices` | notices that `log` dropped messages |
| `otelcol_macos_log_stream_rejected_records` | records dropped after a permanent pipeline error |

The receiver writes each line as one JSON object in the Body and sets `log.source` `macos.unified`. The pipeline runs `logshape/macos_unified` with only the `macosunified` branch, then `resource_detection`, `resource/host` and `resourceversion`. After `logshape` the Body is the message text (`eventMessage`, cut at `macosunified.message_max_bytes`, 2048), the record time is the time of the line, the severity follows `messageType` (`Error` is ERROR, `Fault` is FATAL, `Default` and `Info` are INFO, `Debug` is DEBUG), and the process, thread, user, subsystem, category and sender fields are attributes such as `process.pid`, `process.executable.name`, `macos.subsystem` and `macos.category`. The backtrace, image ids and the raw JSON are not sent. When `eventMessage` is missing or empty, `formatString` becomes the Body. A line that is not valid JSON, or in which both fields are missing or empty, stays as it was, with its `log.source`, and `otelcol_logshape_parse_failed` counts it with the format `macosunified`. See [log shaping](log-shaping.md).

## Install

The install is a live action on a Mac: it needs the user's own typed go, and the release checks never do it.

| Item | Path |
|---|---|
| Binary | `/usr/local/bin/otelcol-edge` |
| Launcher | `/usr/local/libexec/otelcol-edge-launch` (from `deploy/macos/otelcol-edge-launch`) |
| Config | `/usr/local/etc/otelcol-edge/config.yaml` (from `test/configs/macos-edge.yaml`) |
| Storage | `/var/db/otelcol-edge/storage` |
| LaunchDaemon | `/Library/LaunchDaemons/com.example.otelcol-edge.plist` (from `deploy/macos/com.example.otelcol-edge.plist`) |
| Log | `/var/log/otelcol-edge.log` |
| Log archives | `/var/log/otelcol-edge.log.1.gz` to `.5.gz`, made by the launcher |

The service runs as the root account (`UserName` `root` in the plist): `/Library/Logs` and the system log need it. Set the gateway endpoint in the config, copy the files, then:

```sh
sudo chown root:wheel /Library/LaunchDaemons/com.example.otelcol-edge.plist
sudo launchctl bootstrap system /Library/LaunchDaemons/com.example.otelcol-edge.plist
```

Remove it with `sudo launchctl bootout system/com.example.otelcol-edge`; delete the log and its archives (`/var/log/otelcol-edge.log*`) by hand. Rename the `com.example` label before a real install.

## Log rotation

launchd holds `/var/log/otelcol-edge.log` open for append, so a rename by `newsyslog` would leave launchd writing into the renamed file. The launcher rotates by copy and truncate instead, with a background loop that ends when the collector process ends. Once an hour it checks the size. Above 10 MB it gzips a copy of the file, shifts `.1.gz` to `.5.gz` up by one (the old `.5.gz` is dropped), stores the copy as `.1.gz` and empties the live file in place, then logs one `INFO` line. A line written between the copy and the truncate is lost. If `gzip` fails, the log and every archive stay as they were and the launcher logs a `WARN`; it tries again at the next check.

| Variable | Default | Meaning |
|---|---|---|
| `OTELCOL_EDGE_LOG` | `/var/log/otelcol-edge.log` | file to rotate |
| `OTELCOL_EDGE_LOG_MAX_BYTES` | `10485760` | size that triggers a rotation |
| `OTELCOL_EDGE_LOG_KEEP` | `5` | archives kept |
| `OTELCOL_EDGE_LOG_CHECK_SECS` | `3600` | seconds between checks |

To change a value, add an `EnvironmentVariables` dict to the plist (`/Library/LaunchDaemons/com.example.otelcol-edge.plist`) with the variable and its value as strings, then `sudo launchctl bootout` and `bootstrap` the job again. `scripts/test-edge-launch-rotate.sh` tests the rotation with a stub collector in a temp directory.

## Warnings and what runs without root

The collector's own log level is `warn` (`service.telemetry.logs.level` in the config), so `/var/log/otelcol-edge.log` holds warnings and errors only and does not grow with routine output. The launcher `WARN` lines below are written by the launcher, not the collector, and appear at any level. To debug, set the level to `info` (or `debug`) in `/usr/local/etc/otelcol-edge/config.yaml`, then run `sudo launchctl kickstart -k system/com.example.otelcol-edge`; set it back to `warn` afterwards.

The report readers skip a folder they cannot read without a log line. The launcher checks each report folder before it starts the collector and writes one `WARN` line per unreadable folder to `/var/log/otelcol-edge.log` (the launchd stderr log); `grep WARN /var/log/otelcol-edge.log` lists them. The collector then reads the readable folders. The check runs at each start, so a folder that becomes unreadable later gives no line until the next restart.

Without root the unified log and `/Library/Logs/DiagnosticReports` give no rows; the user folder and the host metrics still work. The LaunchDaemon runs as root, so this applies to a collector started by hand.

## Live check

The live check runs for 10 minutes on the Mac and must show rows in the lab ClickHouse.
