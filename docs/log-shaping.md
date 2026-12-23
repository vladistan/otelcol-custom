
# Log shaping (`logshape` processor)

`logshape` turns the raw text of known log formats into records with an official OpenTelemetry shape: a one-line body, official attribute names, one severity table per format and the time of the line. A record is claimed by exactly one parser, called a branch. A record no branch claims passes through unchanged.

Put it in a logs pipeline after the receivers and after any processor that joins multi-line records (`logrecombine`), and before the exporters:

```yaml
processors:
  logshape: {}   # every branch on, every default from code

service:
  pipelines:
    logs:
      receivers: [filelog, syslog]
      processors: [logrecombine, logshape]
      exporters: [otlphttp]
```

## How a record is handled

1. The detector offers the record to the branches in the order of the table below. A cheap check per branch (first byte, minimum length, required text, a `log.source` value or an attribute key) skips branches that cannot claim it.
2. The first branch that claims the record parses it on a copy. When the parse works, the copy replaces the record. When it fails, the record stays as it was and `otelcol_logshape_parse_failed` counts it.
3. A record no branch claims passes unchanged and `otelcol_logshape_unmatched` counts it.
4. A branch may change the resource (`host.name`, `service.name`) or the scope name. The processor then puts each record under the resource and scope that carry what the branch left, so two records of one batch never share a value that belongs to only one of them.
5. A panic inside a branch never reaches the collector. The processor recovers it, leaves the record as it was, counts it in `otelcol_logshape_parse_failed` for that branch and logs it once for each branch, with the stack.

The helpers live under `shape/`, each its own Go module. They import nothing from the processor.

### Journald map bodies

A journald record can arrive with a map body: the text under `text` or `MESSAGE` and the journal fields (`_HOSTNAME`, `_PID`, `SYSLOG_IDENTIFIER`, `PRIORITY`) beside it.

- Every branch reads the text from `text`, then from `MESSAGE`. A map with no string under either key passes unchanged and `otelcol_logshape_unmatched` counts it.
- A branch that shapes the text leaves a map: the shaped text goes back under the key it was read from, and every other key stays. The `journaldprocessor` of the gateway then finds the journal fields it maps to `host.id` and the process attributes.
- `PRIORITY` is dropped only when the branch changed the severity, because the old value no longer matches the record. A branch that leaves the severity as it was keeps `PRIORITY`.
- A string body is shaped as before, and no map is built.
- The `journaldprocessor` needs the receiver's body to stay a map. A stanza parser inside the `journald` receiver that replaces the body with a parsed string (a container log parser, for example) must not run before it, or `container.id`, `container.name`, `service.name`, `log.source` and the image are lost. Put such a parser on the gateway `logshape` instead, before the edge processor is adopted.

A record shaped once is left as it is by a second `logshape` pass at the gateway. `smartd` and `stallcheck` keep an existing `log.record.original`, so the second pass does not replace the raw line with the shaped body.

| Module | What it holds |
|---|---|
| `severity` | one level table per source (word, klog, mongod, ClickHouse, PostgreSQL, pino, Redis), HTTP status and DNS response code mapping, number to text |
| `strip` | ANSI codes, escaped control characters, serial console clean-up, blank-line and prefix checks |
| `rename` | the table of old names and their official names, the integer attribute list, the deprecated name list |
| `body` | one-line body builders: `[component] text`, HTTP and audit lines, byte and duration formatting |
| `multiline` | start and continuation rules, exception splitting, line joining |
| `k8slift` | Kubernetes pod status and object event parsing, node name from a static pod name |
| `principal` | short service names from principals, account aliases, backend service and load balancer names |
| `httpaccess` | the access line parsers (nginx, Influx, oauth2-proxy, uvicorn) and the first `X-Forwarded-For` entry |

## Branches

The detector tries the branches in this order. The first one that claims a record shapes it.

| Branch | Claims | Replaces |
|---|---|---|
| `flow` | a record with `flow.src_as` or `flow.dst_as` | the AS names of the netflow receiver |
| `klog` | a Kubernetes klog line (`I1119 23:05:39.184859 1 file.go:214] "message"`) | `klogprocessor` |
| `uvicorn` | a line that starts with a uvicorn level prefix | `uvicornlogprocessor` |
| `pylogger` | a Python logging line (`LEVEL:logger:message`), with the first line of a traceback; claimed after `uvicorn` | none |
| `collector` | a collector console line whose fields name a component (`otelcol.component.id`), also in a syslog wrapper, or a node-logs row that holds the line in `original_message` | none |
| `mongod` | a mongod structured JSON line (`t`, `s`, `c`, `id`, `ctx`, `msg`, `attr`) | none |
| `gcpjson` | a GCP structured JSON line with `severity` and `message` | none |
| `tracing` | a Rust tracing JSON line with `fields`, `level` and `target` | none |
| `pino` | a pino JSON line with a numeric `level` and `time`, with an optional `[TAG]` prefix | none |
| `springboot` | a Spring Boot console line (`time LEVEL pid --- [thread] logger : text`), with the first line of a stack trace; claimed before `logrus` | none |
| `logrus` | a logrus, zap or slog JSON line, a logrus text line, a zap console line; the `service` key of a JSON line gives `service.name` | `logruslogprocessor` |
| `postgres` | a PostgreSQL server line (`2026-11-19 22:42:20.918 UTC [815116] LOG:  text`) | `postgreslogprocessor` |
| `redis` | a Redis server line (`1:M 19 Nov 2026 23:22:37.151 * text`) | `redislogprocessor` |
| `nginx` | a combined access line | `nginxlogprocessor` |
| `sentry` | a Sentry line (`02:30:21 [INFO] logger: text`) | `sentrylogprocessor` |
| `cisco` | a Cisco, HP switch or WLC line, an access point kernel line behind a device clock (`[*11/19/2026 23:50:11.1234] text`), or a record already marked `cisco_facility`; an IOS or switch line loses its sequence number, device clock and `%FAC-SEV-MNEMONIC:` prefix (facility, level and mnemonic stay as `vstan.cisco.*`), an access point line loses its clock, and a routine message of the `cisco.access_point_downgrade` list drops from WARN to INFO (a list set in config replaces the built-in one) | `ciscologprocessor` |
| `vpnscript` | a script line `[timestamp] text` whose bracket is a timestamp; the only branch that defaults to INFO | none |
| `syslog` | a record with a syslog line in `message`, a `priority`, or a syslog-shaped body; a wrapped line is shaped again by the branch that claims the inner text | `syslogprocessor` |
| `influx` | an InfluxDB `[httpd]` access line | none |
| `oauth2proxy` | an oauth2-proxy access line (client, user, time, upstream, method, path, status, size, duration) | none |
| `coredns` | a CoreDNS query log line, or a `[LEVEL] plugin/errors: ` line of coredns or node-cache | none |
| `gcplb` | a record with `log.source` `lb`; the body host comes from `server.address`, then `url.domain` | none |
| `awselb` | a record with `log.source` `elb` | none |
| `s3access` | a record with `log.source` `s3access` and an empty body | none |
| `gcpiap` | a record with `log.source` `audit`, service `iap.googleapis.com` and a resource attribute `cloud.resource_id` that ends with `%2Fdata_access`, unless an entry of `gcp.audit.authorization` has a `permission_type` other than `DATA_READ`; it runs before `gcpaudit` | none |
| `gcpaudit` | a record with `log.source` `audit` | none |
| `eksaudit` | a record with `log.source` `eks` whose body is a Kubernetes audit event (JSON with `verb` or `auditID`); other `eks` lines pass through | none |
| `cloudtrail` | a record with `log.source` `cloudtrail` | none |
| `rabbitmq` | a rabbitmq line (`2026-11-20 00:27:56.299641+00:00 [info] <0.1.0> text`), with or without ANSI colour codes | none |
| `mosquitto` | a Mosquitto connection, client or bridge line with a UTC time and no level | none |
| `stallcheck` | the stall-check job line `published StallMinutes=2`, with or without the container runtime prefix | none |
| `kaudit` | a kernel audit line that carries an AppArmor decision; spaces and line ends around the line are ignored | none |
| `smartd` | a smartd line (`Device: /dev/ada3, text`) | none |
| `gocd` | GoCD Java wrapper lines (`jvm 1 \| time LEVEL [thread] Class:line - text`), one or several in a record; the class may be an inner class (`Outer$Inner`) | none |
| `cron` | a body that starts with `cron: `, or a journald map body whose `SYSLOG_IDENTIFIER` is `CRON`; the tag or the identifier becomes the service | none |
| `sshd` | a journald map body whose `SYSLOG_IDENTIFIER` is `sshd`; a map without the identifier is not claimed | none |
| `systemd` | a journald record whose identifier is `systemd` or starts with `systemd-` (`systemd-networkd`, `systemd-udevd`, `systemd-logind`); the identifier is read from the map body, else the attribute `syslog.appname`, else `SYSLOG_IDENTIFIER` of the attribute `journald.fields`; a record with none is not claimed | none |
| `openvpn` | an `openvpnstatus` record with an empty body, a user, a `bytes_received` and a `bytes_sent` | none |
| `pbs` | a Proxmox Backup Server task log line in a file named by the task id, or a journald map body whose `SYSLOG_IDENTIFIER` is `proxmox-backup-proxy`, `proxmox-backup-api` or `proxmox-backup` (the file name wins when a record has both) | none |
| `pve` | a whole Proxmox VE task log in one record, ending in a `TASK` result line | none |
| `serialconsole` | a record of a GCE serial console (`cloud.resource_id` names `serialconsole.googleapis.com`); claimed before `syslog` | none |
| `logfmt` | a logfmt line with `msg=`, `level=` or `lvl=`, and `logger=`, `component=`, `module=`, `t=` or `ts=`, but not `time=` | none |
| `clickhouse` | a ClickHouse server line (`2026.11.19 23:01:21.644520 [ 17 ] {} <Information> Logger: text`) | none |
| `calico` | a calico node line (`2026-11-19 22:53:59.699 [INFO][73] felix/summary.go 100: text`) | none |
| `ssmagent` | an amazon-ssm-agent line (`2026-11-19 23:00:14.0871 WARN Component text`) | none |
| `litellm` | a litellm proxy line (`23:01:21 - LiteLLM Proxy:INFO: file.py:12 - text`), with or without colour codes; the component name may have several words (`LiteLLM`, `LiteLLM Router`) | none |
| `stderrhint` | the last text branch: a journal record of a container (`log.source` `journal`, `container.*` in the resource) with the severity ERROR that no branch found a level for; also a PgBouncer line of any journal record with that severity | none |
| `lldpd` | an lldpd neighbour record, a JSON body with `interface`, `chassis_id` and `port_id` | none |
| `k8s` | a Kubernetes pod status line, an event as a JSON object (the `note` of the event, else its `message`) or as `k8s.event.*` attributes, or a record with Kubernetes lift keys | none |
| `charon` | a strongSwan charon line (`07[IKE] <conn\|2> text`) of a record whose resource `service.name` is `strongswan-starter` or `charon` | `charonlogprocessor` |
| `autoscaler` | a cluster autoscaler status row, a JSON body whose `status` has `autoscaledNodesCount` and `autoscaledNodesTarget` | none |
| `macosdiag` | a macOS crash report, one record per report file, of a record whose `log.source` is `macos.diag` | none |
| `macosunified` | a macOS unified log line, the ndjson object the `macos_log_stream` receiver gives, of a record whose `log.source` is `macos.unified` | none |
| `qulogd` | a QNAP QuLog daemon row, a body that starts with `event log: ` or `conn log: `, of a record whose `service.name` is `qulogd` or `qlogd`; claimed before `syslog`, because these rows also carry a `priority` | none |

A branch claims by the shape of the line. The old per-service filters are gone.

**Renamed sources (breaking).** In 0.3.19 the source tagger writes `elb`, `eks`, `s3access`, `lb`, `audit` and `cloudtrail` in place of `aws.elb`, `aws.eks`, `aws.s3access`, `gcp.lb`, `gcp.audit` and `aws.cloudtrail`; no other `log.source` value changes, and nothing already stored is rewritten. Every query, alert, dashboard and retention rule that filters on an old value matches no new record and must change. Scrape collectors and gateways roll together: a record that still carries an old value reaches no renamed branch, passes `logshape` unchanged and is counted in `otelcol_logshape_unmatched` under its old `source`.

## Examples

Each example is one record through the full branch table with the default configuration. Addresses and names are replaced with documentation ranges. A severity of "unset" means the record keeps no severity, because the line carries no level. Attributes listed are the ones the branch writes; `log.record.original` is kept when the branch sets it and is left out here.

**`flow`** claims by attributes, and renames the AS fields in place.

```text
in:    flow.src_as=64496  flow.dst_as=64497  flow.type=netflow_v9  source.address=192.0.2.5
body:  (empty)
sev:   unset
attrs: source.as.number=64496  destination.as.number=64497  flow.type=netflow_v9
```

**`klog`**

```text
in:    W1119 23:05:40.001000       1 reflector.go:561] "Watch failed" err="context deadline exceeded"
body:  Watch failed err="context deadline exceeded"
sev:   WARN
attrs: code.file.path=reflector.go  code.line.number=561  process.pid=1
```

**`uvicorn`**

```text
in:    WARNING:  192.0.2.11:8080 - "POST /api/submit HTTP/1.1" 400 Bad Request
body:  POST /api/submit 400
sev:   WARN
attrs: client.address=192.0.2.11  client.port=8080  http.request.method=POST  http.response.status_code=400
       url.path=/api/submit  network.protocol.name=http  network.protocol.version=1.1  vstan.uvicorn.status_text=Bad Request
```

**`collector`**

```text
in:    2026-11-06T21:12:29.299Z	info	otlpreceiver@v0.164.0/otlp.go:175	Starting HTTP server	{"otelcol.component.id": "otlp", "otelcol.component.kind": "receiver", "endpoint": "127.0.0.1:14418"}
body:  Starting HTTP server
sev:   INFO
attrs: code.file.path=otlpreceiver/otlp.go  code.line.number=175  otel.component.name=otlp  vstan.collector.endpoint=127.0.0.1:14418
```

**`mongod`**

```text
in:    {"t":{"$date":"2026-11-19T22:45:01.000+00:00"},"s":"I","c":"ACCESS","id":20250,"ctx":"conn1131181","msg":"Authentication succeeded","attr":{"mechanism":"SCRAM-SHA-256","principalName":"__system","remote":"192.0.2.10:53720"}}
body:  Authentication succeeded principal=__system remote=192.0.2.10:53720
sev:   INFO
attrs: user.name=__system  client.address=192.0.2.10  client.port=53720  vstan.mongod.id=20250  vstan.mongod.ctx=conn1131181
       vstan.mongod.mechanism=SCRAM-SHA-256
```

**`gcpjson`**

```text
in:    {"message":"slow request","severity":"WARNING","timestamp":"2026-11-19T22:42:01Z","logging.googleapis.com/sourceLocation":{"file":"a/b.go","line":"42","function":"pkg.Run"}}
body:  slow request
sev:   WARN
attrs: code.file.path=a/b.go  code.line.number=42  code.function.name=pkg.Run
```

**`tracing`**

```text
in:    {"timestamp":"2026-11-19T22:41:04.100000Z","level":"INFO","fields":{"message":"Inserted 2 rows","rows":2},"target":"rust_consumer::strategies::writer"}
body:  Inserted 2 rows
sev:   INFO
attrs: vstan.tracing.rows=2   (the target becomes the scope name)
```

**`pino`**

```text
in:    [JOB-RUNNER] {"level":50,"time":1795129202193,"pid":19,"hostname":"app-5d4f7","error":{"name":"TypeError","message":"fetch failed","stack":"TypeError: fetch failed\n    at node:internal/deps/undici"}}
body:  fetch failed
sev:   ERROR
attrs: exception.type=TypeError  exception.message=fetch failed  exception.stacktrace=TypeError: fetch failed ...  process.pid=19
```

**`logrus`** reads logrus JSON and text, zap JSON and console lines, and slog JSON.

```text
in:    {"level":"error","ts":"2025-12-31T04:03:58Z","caller":"controller/reconciler.go:123","msg":"Reconciler error","controller":"backups","error":"boom","stacktrace":"goroutine 1"}
body:  Reconciler error: boom
sev:   ERROR
attrs: code.file.path=controller/reconciler.go  code.line.number=123  exception.message=boom  exception.stacktrace=goroutine 1
       vstan.k8s.controller=backups
```

**`postgres`**

```text
in:    2026-11-19 19:47:24.232 UTC [708688] ERROR:  duplicate key value violates unique constraint "example_key"
body:  duplicate key value violates unique constraint "example_key"
sev:   ERROR
attrs: process.pid=708688
```

A line that starts with `DETAIL:`, `STATEMENT:`, `HINT:` or `CONTEXT:` instead of a level is shaped on its own, and in a body of several lines the first line decides. The text after the colon is the Body, `process.pid` and the record time are set, and the text goes to `vstan.postgres.detail`, `.statement`, `.hint` or `.context` (the later lines fill the other three). The severity is INFO for `STATEMENT` and unset for the other three, which cannot know the level of the line before them. A `QUERY` or `LOCATION` line, a `csvlog` line and another `log_line_prefix` form stay unclaimed, as before.

```text
in:    2026-01-01 00:00:00.000 UTC [123] STATEMENT:  select 1
body:  select 1
sev:   INFO
attrs: process.pid=123  vstan.postgres.statement=select 1
```

**`redis`**

```text
in:    1:S 19 Nov 2026 23:22:38.000 # replica lost
body:  replica lost
sev:   WARN
attrs: process.pid=1  vstan.redis.role=slave   (resource: service.name=redis)
```

**`nginx`**

```text
in:    203.0.113.9 - - [20/Nov/2026:00:26:38 +0000] "POST /api/7/envelope/ HTTP/1.1" 200 41 "-" "sentry.python/2.35.0" "198.51.100.23, 203.0.113.50"
body:  POST /api/7/envelope/ 200 41B
sev:   INFO
attrs: client.address=198.51.100.23  network.peer.address=203.0.113.9  http.request.method=POST  http.response.status_code=200
       http.response.body.size=41  url.path=/api/7/envelope/  user_agent.original=sentry.python/2.35.0
       network.protocol.name=http  network.protocol.version=1.1  vstan.nginx.device_type=bot   (resource: service.name=nginx)
```

**`sentry`**

```text
in:    02:30:21 [INFO] sentry.access.api: api.access (method='GET' view='sentry.web.frontend.home.HomeView' response='302' path='/api/0/projects/' caller_ip='192.0.2.7' user_agent='ELB-HealthChecker/2.0' request_duration_seconds='0.012')
body:  GET /api/0/projects/ 302 12ms
sev:   INFO
attrs: client.address=192.0.2.7  http.request.method=GET  http.response.status_code=302  url.path=/api/0/projects/
       user_agent.original=ELB-HealthChecker/2.0  vstan.http.request.duration=0.012  vstan.sentry.message_type=api.access
       vstan.sentry.view=sentry.web.frontend.home.HomeView   (resource: service.name=sentry)
```

**`cisco`**

```text
in:    661: *Dec 16 00:36:36.024: %SW_MATM-4-MACFLAP_NOTIF: Host 0000.5e00.5305 in vlan 1 is flapping between port Gi4/0/45 and port Gi4/0/43
body:  Host 0000.5e00.5305 in vlan 1 is flapping between port Gi4/0/45 and port Gi4/0/43
sev:   WARN
attrs: network.interface.name=Gi4/0/45  vstan.cisco.facility=SW_MATM  vstan.cisco.mnemonic=MACFLAP_NOTIF  vstan.cisco.severity=4
       log.record.original=(the line)   (resource: service.name=SW_MATM)

in:    %COPY-N-TRAP: The copy operation was completed successfully
body:  The copy operation was completed successfully
sev:   INFO
attrs: vstan.cisco.facility=COPY  vstan.cisco.mnemonic=TRAP  vstan.cisco.severity=N  log.record.original=(the line)

in:    wlc-example: *apfMsConnTask_0: Dec 16 00:00:44.695: %APF-5-CLIENT_ASSOCIATE: apf_80211.c:13338 Client Association: Client MAC: 00:00:5e:00:53:01, AP Name: ap-01, Radio: 2.4GHz , WLAN Id: 1.
body:  Client Association 00:00:5e:00:53:01 ap ap-01 wlan 1 radio 2.4GHz
sev:   INFO
attrs: client.mac.address=00:00:5e:00:53:01  code.file.path=apf_80211.c  code.line.number=13338  thread.name=apfMsConnTask_0
       vstan.cisco.facility=APF  vstan.cisco.mnemonic=CLIENT_ASSOCIATE  vstan.cisco.severity=5  vstan.wifi.ap.name=wlc-example
       vstan.wifi.client.ap=ap-01  vstan.wifi.radio=2.4GHz  vstan.wifi.wlan.id=1

in:    wlc-example: *apfMsConnTask_1: Dec 16 00:01:12.331: %APF-3-ASSOCREQ_PROC_FAILED: apf_80211.c:5120 Failed to process association request: Client MAC: 00-00-5E-00-53-01, WLAN: 1, SSID: ExampleNet.
body:  Failed to process association request 00:00:5e:00:53:01 wlan 1 ssid ExampleNet
attrs: client.mac.address=00:00:5e:00:53:01  vstan.wifi.wlan.id=1  vstan.wifi.ssid=ExampleNet  (and the cisco, code and thread attributes as above)
```

An IOS or switch line starts with an optional sequence number, an optional device clock and the `%FAC-SEV-MNEMONIC:` prefix. With `cisco.rewrite_messages` on, the body keeps only the text after them; a part the line does not have is skipped, and the raw line stays in `log.record.original`. A line with other text before the prefix, or with nothing after it, keeps its body. The severity is the one the line had before the strip. HP switch lines and WLC lines already give the message part.

A wireless controller line of the facility `APF` gets a body of the event text followed by the facts it carries, in the order client MAC, `ap <name>`, `wlan <id>`, `ssid <name>`, `radio <band>`. A fact the line lacks is left out. The facts are read from the labels `Client MAC:`, `Mobile MAC:` (or a MAC after `from`), `AP Name:`, `WLAN Id:` or `WLAN:`, `SSID:` and `Radio:`. `client.mac.address` is written on every APF event that names a client, in lower-case colon form whether the line writes the MAC with colons, hyphens or dots; an event that names no client gets none. `vstan.wifi.client.ap`, `vstan.wifi.radio` and `vstan.wifi.wlan.id` are set as before, and `vstan.wifi.ssid` when the SSID is known. The SSID comes from the line; when the line has none, `wlan_ssids` supplies it from the WLAN id, and with no entry the body and attributes carry no SSID. Other controller facilities and every other `cisco` line keep their body and attributes. The body is rewritten only with `cisco.rewrite_messages` on; the attributes are set either way.

An access point kernel line starts with a device clock, `[*11/20/2026 06:11:26.3538] text`. The branch removes the clock and keeps the original line in `log.record.original`. Access points send these lines at WARN, so a routine message is lowered to INFO. The built-in list has two entries. An entry is a fragment, matched anywhere in the text without regard to case, and only a record that is WARN is changed.

| Fragment | Example line (after the clock) | Result | Why |
|---|---|---|---|
| `pmkr0 lookup` | `hostapd:FT: Skip PMKR0 lookup` | INFO | A routine fast-transition message. |
| `client roamed` | `CLSM[<client mac>]: DELETE_MOBILE payload is ignored - client roamed to other radio in same AP` | INFO | A routine message: the client moved to another radio of the same access point. |

Every other access point line keeps WARN: `DOT11_DRV[0]: Stop Radio0 - Begin` is not on the list and stays WARN.

To change the list, set `cisco.access_point_downgrade` to a list of fragments. A non-empty list replaces the built-in one, so list every fragment you want, including the two above. An empty or missing list keeps the built-in one.

**`syslog`** sets the severity from the priority when there is one. A line taken from the body, with no `message` attribute, is marked `vstan.syslog.parse_error: true`.

```text
in:    Dec 31 10:05:00 alpha sshd[42]: Accepted publickey for deploy
body:  Accepted publickey for deploy
sev:   unset
attrs: log.source=syslog  process.pid=42  vstan.syslog.parse_error=true   (resource: host.name=alpha, service.name=sshd)
```

When `syslog.set_hostname` is on, a record whose `host.name` is missing, empty or ends in a colon takes `net.peer.name`. A host name that is set and does not end in a colon is kept. No peer name leaves the host as it was.

**`influx`**

```text
in:    [httpd] 192.0.2.21 - webuser [20/Nov/2026:00:02:47 +0100] "POST /query?db=metrics HTTP/1.1" 500 31 "-" "InfluxDBClient" 1d2e3f40-aaaa-bbbb-cccc-ddddeeeeffff 20511
body:  POST /query db=metrics 500 31B 20.5ms
sev:   ERROR
attrs: client.address=192.0.2.21  http.request.method=POST  http.response.status_code=500  http.response.body.size=31  url.path=/query
       url.query=db=metrics  user.name=webuser  user_agent.original=InfluxDBClient  vstan.influx.request_id=1d2e3f40-aaaa-bbbb-cccc-ddddeeeeffff
```

The last field of an Influx line is microseconds.

**`oauth2proxy`**

```text
in:    198.51.100.23 - 7f1e2d3c-aaaa-bbbb-cccc-ddddeeeeffff - webuser [2026/11/20 04:42:12] 203.0.113.46:4180 GET - "/app/" HTTP/1.1 "Mozilla/5.0 (X11)" 302 512 0.123
body:  GET /app/ 302 512B 123ms
sev:   INFO
attrs: client.address=198.51.100.23  http.request.method=GET  http.response.status_code=302  http.response.body.size=512  url.path=/app/
       user.name=webuser  user_agent.original=Mozilla/5.0 (X11)  vstan.oauth2proxy.request_id=7f1e2d3c-aaaa-bbbb-cccc-ddddeeeeffff
```

**`coredns`**

```text
in:    [INFO] 198.51.100.42:56818 - 13677 "A IN example.org. udp 24 false 512" REFUSED qr,aa,rd,ra 24 0.000070318s
body:  REFUSED A example.org. 70us
sev:   WARN
attrs: client.address=198.51.100.42  client.port=56818  dns.question.name=example.org.  vstan.dns.question.type=A
       vstan.dns.response_code=REFUSED  vstan.dns.duration=7.0318e-05
```

A `plugin/errors` line, for example `[ERROR] plugin/errors: 2 7.2.0.192.in-addr.arpa. PTR: read udp 192.0.2.10:44123->192.0.2.53:53: i/o timeout` (also `tcp` and the `AAAA` form), is claimed by its prefix: the body is the text after the level bracket, `ERROR` gives ERROR, `WARNING` gives WARN, `INFO` gives INFO, and any other level leaves the severity unset. The line names no client, so the branch sets none and leaves `client.ip` as the source row set it, a reversed query name or a socket address. Other plugin lines (`plugin/reload`, `plugin/forward`) pass unchanged.

**`gcplb`** builds the body `<method> <server.address><url.path> <status>`, for example `GET grafana.example.org/api/live/ws 101`. A query string never reaches the body, whether it sits in `url.path` or in `url.query`, and the request duration is not in the body. `service.name` is the backend service without the `k8s1-<hash>` parts, and the branch sets no namespace attribute. Status 5xx gives ERROR, 4xx gives WARN and every other status gives INFO. The `healthprobe` processor samples the load balancer health checks (agent `GoogleHC/`) and keeps every 4xx and 5xx row. `account_aliases` names the account: every project id with an entry gets that name as `cloud.account.name`, an entry whose name equals the id included, and a project with no entry gets the project id as its name. A row with no project id gets no name.

```text
in:    log.source=lb  http.request.method=get  http.response.status_code=404  url.domain=grafana.example.org  url.path=/missing
       http.request.server.duration=0.012  gcp.load_balancing.status.details=response_sent_by_backend
       (resource: gcp.label.project_id=example-project  gcp.label.backend_service_name=k8s1-0a1b2c3d-monitoring-grafana-3000-4e5f6a7b)
body:  GET grafana.example.org/missing 404 12ms
sev:   WARN
attrs: the input attributes, unchanged   (resource: host.name=example-project  service.name=monitoring-grafana-3000)
```

**`awselb`**

```text
in:    log.source=elb  http.request.method=GET  aws.elb.status.code=502  url.domain=app.example.org
       url.full=https://app.example.org:443/api/v1/bus/status?x=1  aws.elb.target_processing_time=-1
       aws.elb.target_group_arn=arn:aws:elasticloadbalancing:eu-west-1:111122223333:targetgroup/app-tg/0123456789abcdef
       (resource: cloud.account.id=111122223333  cloud.resource_id=app/example-lb/50dc6c495c0c9188)
body:  GET app.example.org/api/v1/bus/status 502
sev:   ERROR
attrs: http.response.status_code=502 (int)  url.path=/api/v1/bus/status  the input attributes, unchanged   (resource: host.name=example-lb  service.name=app-tg)
```

**`s3access`**

```text
in:    log.source=s3access  rpc.method=REST.GET.OBJECT  aws.s3.key=reports/2026/11/summary.csv  http.response.status_code=200
       http.response.body.size=52428  source.address=192.0.2.7  user.id=arn:aws:iam::111122223333:user/backup-sync
       (resource: aws.s3.bucket=example-bucket  cloud.account.id=111122223333)
body:  REST.GET.OBJECT example-bucket/reports/2026/11/summary.csv 200 51.2KiB
sev:   INFO
attrs: client.address=192.0.2.7 (from source.address)  the other input attributes   (resource: host.name=example-bucket  service.name=backup-sync)
```

**`gcpiap`**

```text
in:    log.source=audit  user.email=alice@example.com  gcp.audit.service.name=iap.googleapis.com  gcp.audit.method.name=AuthorizeUser
       gcp.audit.resource.name=projects/proj-example/iap_tcp/locations/us-central1/destGroups/group-1
       (resource: gcp.label.project_id=proj-example  cloud.resource_id=cloudaudit.googleapis.com%2Fdata_access)
body:  alice@example.com AuthorizeUser projects/proj-example/iap_tcp/locations/us-central1/destGroups/group-1
sev:   INFO
attrs: the input attributes, unchanged   (resource: host.name=proj-example  cloud.account.name=proj-example  service.name=alice)
```

`user.email` is the audit principal email, which the Google log entry decoder already writes; the branch only reads it. A non-zero `rpc.status_code` (or `rpc.response.status_code`) appends the status name to the body and sets ERROR; otherwise a record with no severity gets INFO and one that has a severity keeps it. The body keeps the last two method elements. `host.name`, `cloud.account.name` and `service.name` follow `gcpaudit`. The branch claims by the IAP data-access log name, which the decoder writes to the resource attribute `cloud.resource_id`. The decoder does not tell `DATA_READ` from other data-access permission types, so the branch accepts every IAP data-access record unless an authorization entry carries a `permission_type` other than `DATA_READ`. An IAP record of the activity, system event or policy log, a record with no `cloud.resource_id`, and every record of another service pass to `gcpaudit` as before.

**`gcpaudit`**

```text
in:    log.source=audit  gcp.audit.method.name=io.k8s.core.v1.configmaps.get  rpc.status_code=5  user.email=system:addon-manager
       body: io.k8s.core.v1.configmaps.get core/v1/namespaces/kube-system/configmaps/test-config NOT_FOUND
       (resource: gcp.label.project_id=proj-example)
body:  configmaps.get kube-system/test-config NOT_FOUND
sev:   ERROR
attrs: the input attributes, unchanged   (resource: host.name=proj-example  cloud.account.name=proj-example  service.name=addon-manager)
```

A method starting with `io.k8s.` marks a Kubernetes row. Its host is `gcp.label.cluster_name`, else the project; other rows take the project. The service comes from `user.email`, else `user.id`. `cloud.account.name` is the alias of the project in `account_aliases`, or the project id when it has no entry, as in `gcplb`; a row with no project id gets no name. The body keeps the last two method elements and shortens a resource with a `namespaces` or `zones` segment to `scope/name`.

**`eksaudit`**

```text
in:    log.source=eks
       body: {"kind":"Event","level":"Metadata","verb":"update","auditID":"11111111-2222-3333-4444-5555555555ab","user":{"username":"system:serviceaccount:kube-system:test-autoscaler"},"objectRef":{"resource":"leases","namespace":"kube-system","name":"test-autoscaler"},"responseStatus":{"code":409}}
body:  UPDATE leases kube-system/test-autoscaler 409
sev:   WARN
attrs: http.request.method=UPDATE  http.response.status_code=409  vstan.audit.level=Metadata   (resource: host.name=<cluster name>  service.name=test-autoscaler)
```

**`cloudtrail`**

```text
in:    log.source=cloudtrail  rpc.method=ssm.amazonaws.com/GetParameter  aws.principal.type=AssumedRole  aws.principal.arn=arn:aws:sts::111122223333:assumed-role/TestRole/test-session
       aws.request.parameters={"name":"/example/mappings/general"}   (resource: cloud.account.id=111122223333)
body:  ssm:GetParameter /example/mappings/general
sev:   INFO (ERROR for `aws.error.code` AccessDenied, WARN for any other error code)
attrs: the input attributes, unchanged   (resource: service.name=ssm  host.name=TestRole/test-session)
```

An AssumeRole body is `sts:AssumeRole <role> <session>`: the role name in full, the requested session name, else the session of the assumed role user in the response (an EC2 session gives the instance id). An S3 body is `s3:GetObject <bucket>/<key>`; a key over 40 characters is cut in the middle with `..`. `service.name` is the text before the first dot of the event source (`ec2.amazonaws.com` gives `ec2`, `example.org` gives `example`), and `cloudtrail` when the row has no source. `host.name` is the calling principal, which follows `aws.user_identity.type` (or `aws.principal.type`) for every event, not only AssumeRole (`secretsmanager:DescribeSecret` gets the same principal), and is not set when the row names none: AWSService gives the invoking service (`ssm`, or `AWS Internal` when the record says so), AssumedRole gives `<issuer role>/<session>`, AWSAccount gives the account alias or id, SAMLUser, WebIdentityUser and IAMUser give `user.name`, and an account Root gives `root`. A missing or other type gives no principal. A session name of ten or more digits (a timestamp that a program wrote) is machine-generated: it differs on every call, so it is left out of `host.name` and out of the AssumeRole body, and it is kept in `aws.user_identity.session_name`. An AssumedRole principal with such a session is the issuer role name, else the role of `aws.principal.arn`, else none; a shorter digit name or a name with letters stays readable. On an AssumeRole record, `accessKeyId` and `sessionToken` in the `credentials` block of `aws.response.elements` become `[REDACTED]`. Records already stored keep their values.

**Migration from 0.3.19.** The `cloudtrail` output differs from 0.3.19 in four ways. `service.name` is the short service of the event source and no longer the calling principal. `host.name` is the calling principal and no longer the account (the account stays in `cloud.account.id`, and in `cloud.account.name` when it has an alias). A row with no `aws.error.code` has severity INFO where it was unset. A Root principal has `host.name` `root` where 0.3.19 gave the account. Severity for `AccessDenied` (ERROR) and for any other error code (WARN) is as before. A query that reads the principal from `service.name` reads `host.name` now, and a query that reads the account from `host.name` reads `cloud.account.id`.

An IdentityCenterUser row is a seventh caller type. The patched decoder of the scrape image writes `user.id` (the user GUID from `onBehalfOf`) and, for a sign-in event, `aws.service_event.role_name` and `aws.service_event.account_id` (the target account). `host.name` is the name that `user_aliases` gives the GUID, else the whole GUID; a row with no `user.id` sets no `host.name`.

```text
in:    log.source=cloudtrail  rpc.method=sso.amazonaws.com/GetRoleCredentials  aws.principal.type=IdentityCenterUser
       user.id=aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee  aws.service_event.role_name=ReadOnly  aws.service_event.account_id=444455556666
       source.address=203.0.113.9   (resource: cloud.account.id=111122223333)
body:  sso:GetRoleCredentials ReadOnly@444455556666 from 203.0.113.9
attrs: the input attributes, unchanged   (resource: service.name=aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee)
```

The `sso:GetRoleCredentials` body is `<role>@<target account> from <address>`. The account goes through `account_aliases` (the id when it has no entry), a missing role or account drops the `@` part, a missing address drops the `from` part, and a source that is not an address is used as given. The address is in the body of IdentityCenterUser rows only; any other identity type, and any other event of an Identity Center user, gets the plain body of the other CloudTrail rows. `source.address` and `user_agent.original` are attributes of every CloudTrail record and are stored in ClickHouse, a public address among them.

**`rabbitmq`**

```text
in:    2026-11-20 00:28:01.100000+00:00 [warning] <0.512.0> closing AMQP connection, client unexpectedly disconnected
body:  closing AMQP connection, client unexpectedly disconnected
sev:   WARN
attrs: vstan.rabbitmq.pid=<0.512.0>
```

**`mosquitto`** has no level in the line, so the severity stays unset.

```text
in:    2026-11-19T22:56:54: Client auto-7C019B88 disconnected.
body:  Client auto-7C019B88 disconnected.
sev:   unset
```

**`stallcheck`**

```text
in:    2026-11-19T22:56:53.123456789Z stdout F published StallMinutes=3
body:  published StallMinutes=3
sev:   INFO
attrs: vstan.stallcheck.stall_minutes=3
```

**`kaudit`**

```text
in:    audit: type=1400 audit(1795129202.123:456): apparmor="ALLOWED" operation="file_perm" class="net" profile="snap.example-agent" pid=1234 comm="agent" requested="send" addr=203.0.113.9 port=443
body:  [apparmor] ALLOWED file_perm send, profile snap.example-agent, to 203.0.113.9:443
sev:   INFO
attrs: log.source=kernel  vstan.audit.type=1400  vstan.audit.serial=456   (resource: service.name=audit)
```

**`smartd`**

```text
in:    Device: /dev/ada3, FAILED SMART self-check. BACKUP DATA NOW!
body:  Device: /dev/ada3, FAILED SMART self-check. BACKUP DATA NOW!
sev:   ERROR   (unreadable and uncorrectable sectors are WARN)
attrs: vstan.smartd.device=/dev/ada3
```

**`gocd`**

```text
in:    jvm 1    | 2026-11-19 22:00:02,000 WARN  [qtp1-6] MaterialUpdate:7 - Slow poll
body:  Slow poll
sev:   WARN
attrs: code.function.name=MaterialUpdate  code.line.number=7  thread.name=qtp1-6
```

**`cron`**

```text
in:    cron: (root) CMD (/usr/local/bin/backup.sh)
body:  (root) CMD (/usr/local/bin/backup.sh)
sev:   unset
attrs: (resource: service.name=cron)
```

A journald record of the identifier `CRON` with no tag keeps its text and gets the service `cron`.

With `cron.drop` on, a record is dropped and counted in `otelcol_logshape_sampled_out` with the format `cron` when its text is exactly `)`, whatever its service, or when its text matches `MAIL \(mailed .* bytes of output but got status` and either the `cron` branch claimed it or its `service.name` is `/usr/sbin/cron` or ends in `cron` (case-sensitive). The service is read from the resource, else from the record attributes, after the `syslog` branch has set it from the app name; the text is the body after the syslog unwrap, so an untagged syslog row of the cron service is dropped and the same MAIL text from another service is kept. Other `MAIL` lines are kept. With it off (the default) nothing is dropped. With `cron.sources` empty (the default) the option does not look at `net.peer.ip`; run it only in the pipeline of the firewall whose cron cannot mail job output. Known cost of the lone `)` rule: a `)` line that is not the tail of a split cron line, such as the last line of a wrapped message of another program, is dropped as well. With `cron.sources` set to a list of exact `net.peer.ip` strings, the service does not matter: a record is dropped only when its `net.peer.ip` is in the list and its text matches the MAIL pattern or is exactly `)` (the text of the record after the other branches, but a `cron: )` body is not exactly `)`); a record with no `net.peer.ip` is kept. A CIDR range in the list fails the config validation.

**`sshd`** reads the identifier from the journald map body (`SYSLOG_IDENTIFIER`) and claims nothing without it. **`systemd`** reads it from the map body, else from the attribute `syslog.appname`, else from `SYSLOG_IDENTIFIER` of the attribute `journald.fields`, so it also takes the string body that `body_from_message` leaves. An identifier `systemd` or one that starts with `systemd-` becomes `service.name` and replaces the unit name from `_SYSTEMD_UNIT` (`systemd-logind`, not `systemd-logind.service`); a record with no identifier keeps the unit. A failure line (`Failed to `, `Failed with result`, `entered failed state`) is ERROR and the original text goes to `log.record.original`. The shaped text of a map body goes back into the map under its key. A host whose records carry no identifier needs `keep_fields` or `map_extended` on its `journald` processor.

```text
in:    sshd[1201]: Failed password for invalid user admin from 192.0.2.77 port 40022 ssh2
body:  Failed password for invalid user admin from 192.0.2.77 port 40022 ssh2
sev:   WARN   (PRIORITY is dropped from the map)
attrs: user.name=admin  client.address=192.0.2.77  client.port=40022 (int)  (resource: service.name=sshd)
```

A `pbs` daemon line (`[[::ffff:192.0.2.10]:38835] failed to check for TLS handshake: ...`) takes `service.name` from the identifier and an integer `process.pid` from the journal `_PID` when there is one, and keeps the raw line in `log.record.original`. A leading peer `[[::ffff:192.0.2.10]:38835] ` moves out of the body into `client.address` (the `::ffff:` prefix dropped) and an integer `client.port`. A level word in the text (`error`, `warn`, `info` and the like) gives the severity; a line with none keeps its severity and `PRIORITY`.

`sshd` takes the user and the client only when the line carries them: `from <address> port <n>`, `from user <name> <address> port <n>` and `by <address> port <n>` all give the client. `Failed`, `refused connect`, `Invalid user` and `authentication failure` lines are WARN; `Accepted`, `session opened` and `session closed` lines are INFO; any other line keeps its severity. `systemd` keeps the message as the body, sets the service `systemd`, and gives ERROR to `Failed to ...`, `Failed with result` and `entered failed state` lines.

**`openvpn`** builds the body from the attributes the `openvpnstatus` receiver writes.

```text
in:    user.name=user-a  client.address=198.51.100.7  client.port=51234  vstan.openvpn.bytes_received=32715571
       vstan.openvpn.bytes_sent=46766490  vstan.openvpn.connected_since=2026-11-18 18:58:58   (empty body)
body:  user-a connected since 2026-11-18 18:58:58 from 198.51.100.7, in 31.2MiB, out 44.6MiB
sev:   INFO when the record has none; a set severity stays
attrs: the input attributes, unchanged
resource: service.name=openvpn when absent or empty; another value stays
```

**`pbs`** reads the task, datastore and user from the log file name.

```text
in:    2026-11-13T10:03:24+01:00: TASK ERROR: connection error: bytes remaining on stream
       log.file.name=UPID:backup:0001A2B4:0C0D0E10:65F1A2B4:65F1A2C1:backup:data\x2dstore:backup-user@pbs!sync:
body:  [data-store] TASK ERROR: connection error: bytes remaining on stream
sev:   ERROR
attrs: user.name=backup-user@pbs!sync  vstan.pbs.task=backup  vstan.pbs.datastore=data-store   (resource: service.name=backup)
```

**`pve`** keeps the whole task log as the body and takes the severity from the `TASK` result line.

```text
in:    INFO: starting new backup job: vzdump 100 --mode snapshot
       INFO:  17% (14.9 GiB of 87.8 GiB) in 54s, read: 126.3 MiB/s, write: 125.7 MiB/s
       TASK ERROR: broken pipe
       log.file.path=/var/log/pve/tasks/A/UPID:node1:00001A2B:0C0D0E0F:65F1A2B3:65F1A2C0:vzdump::root@pam:
body:  (the whole log, unchanged)
sev:   ERROR   (TASK OK is INFO, TASK WARNINGS is WARN)
attrs: user.name=root@pam  vstan.pve.task=vzdump
```

**`serialconsole`**

```text
in:    [\x1b[0;1;31mFAILED\x1b[0m] Failed to start Docker Application Container Engine.\r\n
       cloud.resource_id=serialconsole.googleapis.com/serial_port_1_output  gcp.label.compute.googleapis.com/resource_name=host-a
body:  [FAILED] Failed to start Docker Application Container Engine.
sev:   ERROR   ([  OK  ] is INFO, a start job still running is WARN)
attrs: (resource: host.name=host-a)
```

A node line `<ts>+0000 <node> <tag>[<pid>]: text` also gives the tag as `service.name` and the pid as an integer `process.pid`. A `level=` word sets the severity (an unknown word leaves it unset), `msg=` gives the body without quotes (else the text after the tag), and two or more sha256 label entries in a row become `[N sha256 labels]`. The full line stays in `log.record.original`.

```text
in:    2026-11-22T10:00:00.123456+0000 node-a gcfsd-v2[2957]: time="2026-11-22T10:00:00Z" level=info msg="mounted layer"
body:  mounted layer
sev:   INFO
attrs: process.pid=2957  (resource: service.name=gcfsd-v2)
```

When the record carries the label `gcp.label.is_text_escaped` (as `true` or the text `true`), the escaped quotes of a node line are undone before `level=` and `msg=` are read, up to three layers (`\"` and `\\\"` both become `"`), so `msg=\"example message\"` gives the body `example message`. Backslashes still left before quotes are then removed from the Body (see below). A record without the label is read as written: a `msg="..."` value that holds `\"` still ends at its true closing quote, and the Body keeps the backslashes (`msg="unable \"x\" to open"` gives `unable \"x\" to open`). A node line whose text starts with a klog header with a valid date (`I1123 02:00:02.000000 1234 server.go:55] ...`) goes to the `klog` branch: the Body loses the header, `code.file.path` and `code.line.number` carry the source position, the record time is the klog time, and the severity comes from the first letter (`I`, `W`, `E` or `F`). `service.name` and `process.pid` stay as the tag set them. A klog look-alike with no valid date (month 13, for example) is not handed over: its text keeps the `serialconsole` shape and the severity of the first letter. A record whose body is a map with no `text` or `MESSAGE` string passes unchanged.

A line with no `tag[pid]` part gets `service.name` from its shape: a kernel uptime line gives its program and `process.pid`, or `kernel`; a systemd progress line gives `systemd`: one that starts with the marker `[ OK ]`, `[FAILED]`, `[DEPEND]` or a running job marker of asterisks such as `[***]`, or with the verb `Starting`, `Stopping`, `Mounting`, `Unmounting`, `Started`, `Stopped`, `Stopped target`, `Mounted`, `Unmounted`, `Reached`, `Finished`, `Activating`, `Deactivating`, `Reloading`, `Reloaded`, `Listening on` or `Created slice` followed by a space and a word that is not plain lower-case text, or by any word when the line ends with a period (`Starting point of text` gets no service) (`[FAILED]` ERROR, `[DEPEND]` WARN, a running job WARN, else INFO); a containerd dump line gives `containerd` (INFO unless a `level=` word says else); a PCI or EFI driver line gives `firmware`, with no severity; a UEFI boot menu or TPM line gives `firmware` too, and INFO only when the record has no severity. The shapes are `Select Item: N` or `Select Item: N x N` (each N decimal or `0x` hex, ending at a character that is not a letter or digit), `LogFormat - N x H`, `Tcg2Protocol = ...`, `Dxe...MeasureBootHandler - Success`, `Supported PCRs - Count`, `GetSupportedAndActivePcrs - Count`, `ReadPcr - N`, `ReadPcr - HashAlg = ...` and `None of Tcg2Protocol/CcMeasurementProtocol is installed.`; a text line such as `Select the item` gets none. Other lines keep no `service.name`. A `[cloud.kubernetes.monitoring.proto.SerialportLog]` line gives `serialportlog` and INFO. A tagged line that starts with a date, a time and a level word takes that severity. A record that is only the `ESC M` cursor code is dropped. A kernel line that reports a CPU going online or offline, a link coming up or ready, or a carrier acquired, lost, on or off gets INFO and keeps its service. So does every kernel line of the program `retag-preloaded-images.sh`, which writes its tag lines, its bare digests and a containerd deprecation notice there; a severity the record already has is kept. An installer line `YYYY-MM-DD HH:MM:SS LEVEL text`, also with `,ms` or a zone (`+0000`, `UTC`), takes the level word as its severity and gets no service; an indented continuation line gets none either. A row that no rule names keeps an empty `service.name`; there is no catch-all service. A `service.name` or severity the record already has is kept. With `gcp.label.is_text_escaped`, backslashes left before quotes are removed from the Body, except in text that holds JSON.

**`logfmt`**

```text
in:    logger=plugin.x t=2026-11-19T22:42:20.918289Z level=info msg="performing QueryData" dsName=a url=/b source=write_handler.go:254
body:  performing QueryData dsName=a url=/b
sev:   INFO
attrs: code.file.path=write_handler.go  code.line.number=254
```

**`clickhouse`**

```text
in:    2026.11.19 23:01:22.100000 [ 17 ] {4b1c-77} <Error> executeQuery: Code: 60. DB::Exception: no table
body:  Code: 60. DB::Exception: no table
sev:   ERROR
attrs: thread.id=17  vstan.clickhouse.query_id=4b1c-77
```

**`calico`**

```text
in:    2026-11-19 22:54:00.100 [WARNING][73] felix/sync.go 12: Resync took longer than expected
body:  Resync took longer than expected
sev:   WARN
attrs: code.file.path=felix/sync.go  code.line.number=12  thread.id=73
```

**`ssmagent`**

```text
in:    2026-11-19 23:00:14.0871 WARN EC2RoleProvider Failed to connect to Systems Manager
body:  Failed to connect to Systems Manager
sev:   WARN
```

**`litellm`**

```text
in:    07:13:58 - LiteLLM Proxy:INFO: policy_registry.py:577 - Synced 0 production policies and 0 draft/published (by ID) from DB to in-memory registry
body:  Synced 0 production policies and 0 draft/published (by ID) from DB to in-memory registry
sev:   INFO
attrs: code.file.path=policy_registry.py  code.line.number=577
```

**`stderrhint`** claims a journal record of a container whose severity is ERROR only because it came from the stderr stream, and clears that severity. A body with the word `error`, `fatal`, `panic`, `exception` or `traceback` (any case, whole word) keeps its severity. A PgBouncer line takes the level of its own level word.

```text
in:    listening on 0.0.0.0:3000   (log.source=journal, container.id in the resource, severity ERROR from stderr)
body:  listening on 0.0.0.0:3000
sev:   unset
```

A PgBouncer line takes its own level word instead: a journal record with the severity ERROR whose text starts `YYYY-MM-DD HH:MM:SS.mmm ZONE [pid] LEVEL` with LEVEL `LOG`, `DEBUG`, `WARNING`, `ERROR` or `FATAL`, and whose `service.name` (resource, else record) holds `pgbouncer` or whose journal identifier is `pgbouncer`, gets INFO, DEBUG, WARN, ERROR or FATAL. The record needs no `container.*` key, and the text stays as it is. A line of that shape from another service is cleared as above, and a line of a record that is not of the journal is not touched.

```text
in:    2026-01-01 00:00:00.000 UTC [1] WARNING pooler error: no such database: appdb   (log.source=journal, service.name stack-pgbouncer-1, severity ERROR from stderr)
body:  2026-01-01 00:00:00.000 UTC [1] WARNING pooler error: no such database: appdb
sev:   WARN
```

**`lldpd`**

```text
in:    {"observed_at":"2026-11-20T13:06:13Z","interface":"eno2","via":"LLDP","chassis_id":"00:11:22:33:44:55","chassis_name":"switch-48.example.net","chassis_descr":"...","mgmt_ip":["192.0.2.39"],"port_id":"Gi4/0/18","port_descr":"GigabitEthernet4/0/18"}
body:  eno2 sees switch-48.example.net port Gi4/0/18 192.0.2.39
sev:   unset
attrs: network.interface.name=eno2  client.mac.address=00:11:22:33:44:55  client.address=192.0.2.39  vstan.lldp.* (the other fields; the
       multi-line chassis description stays an attribute)
```

The record time is `observed_at`.

**`k8s`**

```text
in:    Pod team-a/web-1: Running (1/1 ready) on node-b
body:  Running (1/1 ready)
sev:   unset
attrs: k8s.pod.status.phase=Running   (resource: k8s.pod.name=web-1  k8s.namespace.name=team-a  k8s.node.name=node-b  host.name=node-b  service.name=web-1)

in:    {"involvedObject":{"kind":"Pod","name":"web-1","namespace":"team-a"},"reason":"BackOff","message":"Back-off restarting failed container","type":"Warning","source":{"host":"node-b"}}
body:  BackOff: Back-off restarting failed container
sev:   WARN
attrs: (resource: host.name=node-b  k8s.namespace.name=team-a  k8s.pod.name=web-1  service.name=Pod/web-1)
```

**`charon`** claims a strongSwan charon line of a record whose resource `service.name` is `strongswan-starter` (a journal record) or `charon` (a syslog record), with or without the `.service` suffix. Any other service, or a line of that service that is not a charon line, passes to the other branches.

```text
in:    13[IKE] <vpn-client|82> CHILD_SA vpn-client{3} closed
body:  [IKE] CHILD_SA vpn-client{3} closed
sev:   unset
attrs: thread.id=13  ipsec.component=IKE  ipsec.connection_id=vpn-client  ipsec.connection_seq=82
       ipsec.child_sa=vpn-client  ipsec.child_sa_num=3  ipsec.child_sa_state=closed  log.record.original=(the line)

in:    15[IKE] received AUTH_FAILED notify error
body:  [IKE] received AUTH_FAILED notify error
sev:   ERROR
```

`thread.id` is an integer (`07` gives 7, `00` gives 0); a thread that is not digits sets none. A line with no `<connection|number>` part sets no `ipsec.connection_*`. Other `ipsec.*` attributes come from packet, CHILD_SA, IKE_SA, SPI, traffic selector, proposal, DELETE and authentication lines. A packet line and a proposal line get a shorter body.

The severity comes from the text. A line that reports a failure (`AUTH_FAILED`, a failed authentication or signature, a missing key or config, `giving up after`, `failed to`) is ERROR. A refused proposal, a retransmit, `unable to`, an `INVALID_*` or `TS_UNACCEPTABLE` notify, a peer that does not respond, or the words `error` and `failed` give WARN. The table never gives INFO, and a line it does not know keeps the severity it arrived with.

`charon` replaces the `charonlog` processor. List one of the two in a pipeline, never both: `charonlog` rewrites the same lines before `logshape` sees them and writes `ipsec.thread_id` as text.

**`autoscaler`** claims a JSON body whose `status` object holds `autoscaledNodesCount` and `autoscaledNodesTarget`. A body that lacks one of the two is not claimed. A count or target that is not an integer leaves the record as it was and `otelcol_logshape_parse_failed` counts it.

```text
in:    {"status":{"autoscaledNodesCount":3,"autoscaledNodesTarget":5,"clusterWide":{"health":{"status":"Healthy"}}}}
body:  autoscaler nodes 3/5
sev:   unset
attrs: vstan.autoscaler.nodes=3  vstan.autoscaler.target=5  log.record.original=(the row)
```

A row whose count differs from its target is always kept. A row whose count equals its target is sampled: the branch keeps the share set in `autoscaler.keep_ratio` (default `0.2`) and drops the rest. `otelcol_logshape_sampled_out` counts the dropped rows, so the rows out plus that count equal the rows in.

**`macosdiag`** claims a record whose `log.source` is `macos.diag`: the text of one macOS report file (`.ips`, `.crash`, `.diag` or `.panic`), as the macOS edge collector reads it. The kind comes from the file extension in `log.file.name` (else `log.file.path`), and without one from the text. The Body is `<name> <label>, <OS>, <time>` and `: <detail>` when the report has one: the label is `bug_type <n>` for an `.ips` file and the kind otherwise; the detail is the exception type and signal (`.ips`, `.crash`), the event (`.diag`) or the panic string (`.panic`). An `.ips` file with a valid header line and no valid JSON body still gets the summary without the detail. Text of no known layout is left as it was and `otelcol_logshape_parse_failed` counts it. `process.executable.name`, `os.description`, `macos.report.kind` and `macos.report.bug_type` are set when known, the report time becomes the record time when it parses, and the severity is ERROR for a crash or panic and WARN for a `.diag`. The report text is kept in `log.record.original`, cut at `macosdiag.original_max_bytes` on a character boundary; a cut sets `log.record.original.truncated` to `true`. Any `.ips` whose body has a non-empty string `macOSPanicString` also gets `macos.panic.summary`, the first line of that string (a leading byte order mark and surrounding white space removed) cut at `macosdiag.panic_summary_max_bytes` on a character boundary; `macos.panic.cpu` (an integer), the `N` of `Panic(CPU N,` on that line, when present; and `macos.panic.kind`, only when the text after `): ` holds a known phrase (case-insensitive): `NMIPI for unresponsive processor: TLB flush timeout` gives `nmipi_tlb_flush_timeout`, `watchdog timeout` gives `watchdog_timeout` and `Kernel trap at` gives `kernel_trap`. This holds for a Bridge OS panic report and for a macOS kernel panic report alike. A panic string whose first line is blank (empty, or only spaces or tabs) is unusable. A Bridge OS report (`os_version` starting exactly with `Bridge OS`, in that case) without a usable panic string, because its body is not JSON or `macOSPanicString` is missing, empty, blank on the first line or not a string, is left unchanged and `otelcol_logshape_parse_failed` counts it. Other `.ips` reports are unaffected: a `macOSPanicString` of another type only means no panic attributes, and the exception detail stays. A resource with no `service.name` gets `process.executable.name`; a report with no process name gives the file name before `_YYYY-MM-DD-HHMMSS_` (`rsync_2026-01-02-170843_host.diag` gives `rsync`), and any other file name leaves it unset.

```text
in:    {"app_name":"ExampleApp","timestamp":"2026-11-30 10:15:02.00 -0500","bug_type":"309","os_version":"macOS 14.5 (23F79)",...}  (header line of an .ips file, then the JSON body)
body:  ExampleApp bug_type 309, macOS 14.5 (23F79), 2026-11-30 10:15:02.00 -0500: EXC_BAD_ACCESS (SIGSEGV)
sev:   ERROR
attrs: process.executable.name=ExampleApp  macos.report.kind=ips  macos.report.bug_type=309  os.description=macOS 14.5 (23F79)  log.record.original=(the report)
```

**`qulogd`** claims a row of a record whose `service.name` is `qulogd` or `qlogd` (two QNAP devices name the daemon differently; both are parsed the same way) and whose body starts with `event log: ` or `conn log: `. Each row is a list of `Label: value` fields in a fixed order; a value `---` is empty and sets nothing. An event row (`Users`, `Source IP`, `Computer name`, `Application`, `Category`, `Content`) gives the body `Content` without its leading `[<Application>] ` and sets `vstan.qnap.application`, `vstan.qnap.category`, `vstan.qnap.computer_name`, `user.name` and `client.address`. A conn row (`Users`, `Source IP`, `Computer name`, `Connection type`, `Accessed resources`, `Action`) gives the body `<user> <Action> from <ip> via <type> (<resource>)` with each empty part left out, and sets `vstan.qnap.connection_type`, `vstan.qnap.resource`, `event.action` and `event.outcome` (`success` for `Login Success`, `failure` for `Login Fail`, unset otherwise). A text with a quoted disk label that ends in `: Connected.` or `: Disconnected.` also sets `vstan.qnap.disk` (from the first to the last double quote) and `vstan.qnap.state`. The severity stays as the syslog priority set it. The branch sits before `syslog` in the order, so a row that carries a `priority` is shaped here and does not get `vstan.syslog.parse_error`. A row with a missing label or another label order stays unchanged and counts under `otelcol_logshape_parse_failed{format="qulogd"}`. The colon after the first label is optional (`Users: alice` and `Users alice` both parse), `Application` and `Category` may be `---` and then set no attribute, and the `[<Application>] ` prefix is removed from `Content` only when it equals the `Application` value, so a row with `Application: ---` keeps the whole `Content` as the body. The event log rows were checked against real rows from two devices; the conn log rows follow the documented layout and have not been seen in real data.

**`macosunified`** claims a record whose `log.source` is `macos.unified` and whose Body is the JSON object the `macos_log_stream` receiver writes for one unified log line. The Body becomes `eventMessage`, or `formatString` when `eventMessage` is empty, cut at `macosunified.message_max_bytes` on a character boundary; a cut sets `macos.message.truncated` to `true`. The record time becomes `timestamp` with its offset (a fraction of any length, or none, is read); a time that does not parse leaves the record time as it was. The severity follows `messageType`: `Error` is ERROR, `Fault` is FATAL, `Default` and `Info` are INFO, `Debug` is DEBUG, and any other value leaves the severity unset. These attributes are set when the field has a value: `process.pid`, `process.executable.path`, `process.executable.name` (the last path element), `thread.id`, `user.id` (a string), `macos.subsystem`, `macos.category`, `macos.event_type`, `macos.sender.path`, `macos.activity_id` (only when not 0, a string), `macos.trace_id` (a string) and `boot.id`. The `backtrace`, the image ids, the program counter, `machTimestamp`, the `formatString` of a record that has a message and the raw JSON are not kept. A Body that is not JSON, or a record with neither `eventMessage` nor `formatString`, is left as it was, `otelcol_logshape_parse_failed` counts it with the format `macosunified`, and the processor logs the first such record of the process at WARN. The branch does not drop or sample records. A resource with no `service.name` gets `process.executable.name`.

```text
in:    {"messageType":"Error","eventMessage":"example-daemon: connection to 192.0.2.10 failed with 61","timestamp":"2026-12-01 23:36:01.016401-0500","processID":123,"processImagePath":"/usr/libexec/example-daemon","subsystem":"org.example.app","backtrace":{...},...}
body:  example-daemon: connection to 192.0.2.10 failed with 61
sev:   ERROR
time:  2026-12-02 04:36:01.016401 UTC
attrs: process.pid=123  process.executable.path=/usr/libexec/example-daemon  process.executable.name=example-daemon  macos.subsystem=org.example.app  ...
```

**`springboot`** claims a Spring Boot console line by its shape: a date and clock, a level of `TRACE`, `DEBUG`, `INFO`, `WARN`, `ERROR` or `FATAL`, a numeric pid, `---`, one or two bracketed items and the logger before a colon. It reads three forms: the Spring Boot 3 form with an ISO time and a zone (`Z` or an offset), the older form with a space and no zone, and the 3.4 form with an application bracket before the thread. A time with no zone is read as UTC. A line with the shape but a level outside the six or a pid that is not a number is not claimed and is not counted as a parse failure.

```text
in:    2026-11-22T14:38:13.666Z ERROR 7 --- [demo-app] [nio-8080-exec-1] c.e.demo.Controller : Request failed
body:  [c.e.demo.Controller] Request failed
sev:   ERROR
time:  2026-11-22T14:38:13.666Z   scope: c.e.demo.Controller
attrs: process.pid=7  thread.name=nio-8080-exec-1  vstan.springboot.application=demo-app  log.record.original=(the line)
```

The body drops the pid, `---`, the thread and the padding of the logger; an empty message gives `[logger]`. For a stack trace merged by `logrecombine` the body stays the header `[logger] message`, and the trace is in `exception.stacktrace`: `logrecombine` sets it with `exception.type` and `exception.message`, and the branch keeps all three; when the attribute is unset, the branch sets it to the whole merged text, header included, as `logrecombine` does. The branch sits before `logrus` and `postgres`, which can read a line that starts with a date, and its gate skips every body that does not start with a digit and hold ` --- [`. `gocd` claims a line that starts with `jvm ` and `springboot` one that starts with a date, so neither takes the other's lines.

A stack trace arrives as a header line and then `at ...`, `Caused by: ...` and `... N more` lines. The branch claims the header line, so a record that holds the whole trace is shaped from its first line: the body and the severity are those of the header, and the whole text stays in `log.record.original`. `logrecombine` merges the lines: with its default `is_first_entry_pattern` (an ISO date with `T`) it starts a new entry at the first and third forms and appends the lines that follow. The older form has a space in place of the `T`, so the default does not start an entry at it; a pipeline that carries it sets `is_first_entry_pattern: '^\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2}'`. Without `logrecombine` the continuation lines are separate records, are not claimed and pass unchanged.

**`pylogger`** claims a line of the Python logging default format, `LEVEL:logger:message`: a level of `DEBUG`, `INFO`, `WARNING`, `WARN`, `ERROR`, `CRITICAL` or `FATAL`, a colon with no space, a logger of letters, digits, `_` and `.`, and a second colon. The logger ends at that colon, so a colon in the message stays in the message. A token that is not a level (`LOG:app:text`) or a logger with another character is not claimed and is not counted as a parse failure. The sample file holds a real line of a Python service (`# provenance: real`) with the service and host names left out; the other fixtures of the tests are invented.

```text
in:    INFO:app.core:key: value
body:  [app.core] key: value
sev:   INFO
scope: app.core
attrs: log.record.original=(the line)
```

`WARNING` gives WARN and `CRITICAL` gives FATAL; the other tokens give their own level. A uvicorn line (`INFO:     started`, a colon and then spaces) has no logger and stays with `uvicorn`, which comes first in the table, as do the lines of every other branch. A traceback arrives as a header line and then `Traceback (most recent call last):`, `File ...` and the exception line. The branch claims the header line, so a record that holds the whole traceback is shaped from its first line: the body and the severity are those of the header (`logrecombine` marks such a record ERROR, and the level of the header replaces that), and the whole text stays in `log.record.original`. `logrecombine` appends the lines that follow a header, but its default `is_first_entry_pattern` starts an entry only at an ISO date with `T`, so two logging lines that arrive within `gap_timeout` are merged into one record. A pipeline that carries these lines sets `is_first_entry_pattern: '^(DEBUG|INFO|WARNING|WARN|ERROR|CRITICAL|FATAL):[A-Za-z0-9_.]+:'`. Without `logrecombine` the traceback lines are separate records, are not claimed and pass unchanged.

**`vpnscript`** claims a script line of the form `[timestamp] text` when the bracket parses as a timestamp, and nothing else. Leading spaces and a trailing carriage return are trimmed before the claim. The timestamp forms are an ISO date and clock with a `T` or a space, an optional fraction and an optional zone (`Z`, `+01:00` or `+0100`), and the two forms of the `date` command (`Sun Nov 22 14:38:13 UTC 2026` and `Sun Nov 22 14:38:13 2026`). A time with no zone is UTC, and the zone abbreviation of a `date` form is read as UTC too. The sample file holds ten real lines of a VPN configuration script, with the host name replaced (`# provenance: partly real; real lines: 1-10`); the other timestamp forms are invented.

```text
in:    [2026-11-22T14:38:15+01:00] connection error on tun0
body:  connection error on tun0
sev:   ERROR
time:  2026-11-22T13:38:15Z
attrs: log.record.original=(the line)
```

The body is the text after the bracket. The severity is INFO unless the text names `ERROR`, `WARN`, `WARNING` or `FATAL` as a whole word, in any case; the highest level named wins. This is the one branch that defaults to INFO: every other branch leaves the severity unset when the line names none. A bracket that is not a timestamp (a thread name, a level tag, a date with no clock) is not claimed, so `sentry`, `pino` and `cisco` keep their lines. The branch sits after `cisco` and before `serialconsole` and `syslog`, and its gate skips every body that does not start with a bracket, after leading white space.

### Gluing wrapped serial console lines

The GCE serial console wraps a long line at a width of roughly 520 to 1100 characters and sends each piece as a record of its own. Only the first piece carries the tag (`<ts>+0000 <node> <tag>[<pid>]:`); the others are cut inside a token, often inside a sha256 digest, and every piece ends in `\r\n` like a whole line, so the end of a record is no boundary. The `logrecombine` processor glues them when its glue options are set; run it before `logshape`, so the branch shapes the whole line and counts a split hash list as one run.

```yaml
processors:
  logrecombine/serial:
    combine_field: body
    source_identifier: resource.gcp.label.instance_id   # the node
    container_identifier: ""
    require_attribute: gcp.label.is_text_escaped         # only these records are touched
    is_first_entry_pattern: '^[0-9]{4}-[0-9]{2}-[0-9]{2}T[^ ]+\+0000 [^ ]+ [^ ]+\[[0-9]+\]:'
    empty_patterns: ['^\\r\\n$']
    never_glue_patterns: ['^\[ *[0-9]+\.[0-9]+\]', '\\x1b']   # the reference config lists six
    min_previous_length: 515
    fragment_suffix: '\r\n'
    max_text_size: 65536
    gap_timeout: 2s
    max_timeout: 10s
```

`test/configs/scrape.yaml` holds the full list and puts the processor in `logs/gcp`, before `logshape/gcp`. The rules, for each record that has the `require_attribute` label, in the order of the node:

| The record | What happens |
|---|---|
| matches `empty_patterns`, or has no text | the open sequence of the node is passed on, the record is dropped |
| matches `never_glue_patterns` | the open sequence is passed on, the record goes on alone |
| matches `is_first_entry_pattern` | the open sequence is passed on, the record starts a new one |
| any other record, and the last fragment is at least `min_previous_length` long | the record joins the open sequence |
| any other record, nothing open or the last fragment is shorter | the open sequence is passed on; the record starts a sequence when it is at least that long, else it goes on alone |

A wrapped fragment reaches the wrap width and the last piece of a line is shorter, so a short fragment ends a sequence. A standalone line (a kernel line, a colour-coded console line, an ssh key block, a syslog line, a hex dump) is never glued, even when it follows a long fragment.

The `fragment_suffix` is removed from every fragment but the last, so a digest that was cut at a boundary is whole again. The joined text is the body of the record of the first fragment, and `log.record.original` takes the same text when the record has it; every other attribute is the first fragment's. A sequence is passed on when the next record ends it, after `gap_timeout` with no new fragment, after `max_timeout` in all, at `max_text_size` bytes, and at shutdown. A record without the label, or without the node attribute, passes untouched and neither ends nor joins a sequence.

A fragment whose `log.record.uid` is not above the previous one of its node still joins, in the order it arrived, and is counted. `source_identifier` reads `resource.<name>` as a resource attribute and `attributes.<name>` as a record attribute whose name may hold dots; the name `attributes.a.b` keeps meaning attribute `a` when no attribute `b.a` exists.

A line that a standalone row interrupts (a console line in the middle of a hash list) keeps its first part cut, because no rule can join across a row that is not a fragment. This is rare: well under one wrapped line in a hundred on the sample the rules were measured on.

| Metric | Meaning |
|---|---|
| `otelcol_logrecombine_glued` | Records made of two or more fragments. |
| `otelcol_logrecombine_uid_not_rising` | Records whose uid did not rise above the previous one of their node. |
| `otelcol_logrecombine_empty_dropped` | Empty records dropped after the glue. |
| `otelcol_logrecombine_closed` | Sequences passed on, by label `close_reason`: `timeout`, `size`, `never_glue`, `short_row` or `new_first_row`. A bare row, a node eviction and the shutdown are not counted. |
| `otelcol_logrecombine_flush_failed` | Records of timer flush batches the next consumer rejected. A rejected batch is held and sent again on the next 5 ms ticks, up to 3 times. |
| `otelcol_logrecombine_flush_dropped` | Records of batches dropped after the third retry failed. |

In the buffer mode (no `require_attribute`), a buffer that holds a Python traceback (a line that starts with a space or a TAB, or the line `Traceback (most recent call last):`) ends at its exception line. The row is ERROR when its first line had a lower severity, and the next line with no timestamp starts a new row. Empty ERROR rows join the buffer and add no text. The `max_batch_size` limit waits for the next line that is not a frame.

### Python traceback in `full_message`

After the branches ran, a record whose `full_message` attribute holds `Traceback (most recent call last):` gets `exception.stacktrace`: the text of `full_message` from the first marker on, so a prefix before the marker is left out. `full_message` is not changed, the name `stack_trace` is never written, and a record without the marker is not touched. The rule runs for every record, so it also applies to `uvicorn` and `litellm` records, and it replaces a value that a branch put in `exception.stacktrace`.

A `uvicorn` access line, also from a litellm container, gets the body `METHOD path status` (for example `POST /chat/completions 200`) with `rewrite_messages` on, which is the default. The `litellm` branch shapes the proxy's own log lines and sets no HTTP body. A litellm journal record whose `full_message` holds the proxy line and a traceback keeps the body of the first line and gets `exception.stacktrace` from the marker on.

The edge container parsers for PostgreSQL, GoCD, litellm access lines and litellm proxy lines are covered by the `postgres`, `gocd`, `uvicorn` and `litellm` branches. The branches write the same facts under OpenTelemetry names (`process.pid`, `thread.name`, `code.function.name`, `code.line.number`, `code.file.path`, `client.port` as a number). Two results differ on purpose: a 4xx or 5xx access line gets the severity of its status, and an access line with a query string gets the body `METHOD path query status` and a separate `url.query`.

### Joining traceback lines

A traceback or a Go stack trace that arrives as one record per line is joined by `logrecombine` with `traceback_join: true` (see the README). The joined record keeps its header line as the body, takes the severity of the ERROR record before it in the same stream and holds the trace in `exception.stacktrace`. With the option off the records pass as they arrive.

## Configuration

```yaml
processors:
  logshape:
    branches: [klog, nginx, cisco]   # default: every branch
    hints:                           # default: none
      nginx: {service: tea-frontend} # service.name, scope name or log.source must equal
    account_aliases:                 # default: none
      "111122223333": prod
    user_aliases:                    # default: none
      "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee": test-user
    wlan_ssids:                      # default: none
      "1": ExampleNet
    klog:
      year: 0                        # scalar: replaces the year taken from the record time
      static_pod_prefixes: [kube-vip-] # list: extends the defaults
      level_overrides: {W: error}    # map: replaces the default for that key
```

Code holds every default. A scalar in the configuration replaces it, a list extends it, a map replaces it per key. One list is the exception: a non-empty `cisco.access_point_downgrade` replaces the built-in list, so an operator can remove a built-in message from it (an empty list keeps the built-in one).

| Key | Type | Default | Meaning |
|---|---|---|---|
| `branches` | list | every branch | The branches that may claim a record. An unknown name fails validation. |
| `hints` | map of branch to `{service, scope, source}` | none | Narrows a branch to records from one service, scope or source. Every field that is set must match. A hint for an unknown branch fails validation. |
| `account_aliases` | map | none | Cloud account or project id to a display name, for the load balancer, bucket, audit and CloudTrail branches. The audit and `gcplb` branches set `cloud.account.name` for every GCP project: the alias of an entry (an identity entry included), or the project id when it has no entry. The AWS branches set it only for an account with an entry. An empty id or alias fails validation. |
| `aws_default_account_id` | string | none | The `cloud.account.id` of CloudTrail, load balancer, S3 access and Lambda records that arrive with none, for example `<your-account-id>`. It is set on the resource before the branches run, so `account_aliases` applies to it. A resource whose records are not all of those sources, or where any record carries its own id, is left unchanged. Keep the id in the config only. |
| `user_aliases` | map | none | Identity Center user GUID to a name, for the caller (`service.name`) of CloudTrail events. An empty GUID or name fails validation and the message names the entry. |
| `wlan_ssids` | map | none | WLAN id to SSID, for APF wireless controller lines that name the WLAN but not the SSID. The SSID of the line wins over the map. An empty id or SSID, or an id that is not a number, fails validation and the message names the entry. |
| `gcp_lb_error_values` | list | `unsupported_method`, `invalid_http2_request_content_length` | Load balancer status details that raise a record to WARN. The list extends the built-in one. |
| `service_name_overrides` | map | none | A service name a branch derived, to the name that replaces it. A name not in the map is untouched and an empty derived name is never overridden. Only `service.name` on the resource changes. It applies to every branch. |
| `k8s.static_pod_nodes` | list | none | Extends the node names that static pods are known to run on. |
| `autoscaler.keep_ratio` | float | `0.2` | The share of autoscaler rows with a count equal to the target that is kept, from 0 to 1. A value outside that range fails validation. Rows with unequal count and target are always kept. |
| `macosdiag.original_max_bytes` | int | `16384` | The most bytes of a macOS report kept in `log.record.original`; a longer report is cut on a character boundary and gets `log.record.original.truncated`. A value below 1 fails validation. |
| `macosdiag.panic_summary_max_bytes` | int | `256` | The most bytes of the first panic line kept in `macos.panic.summary`; a longer line is cut on a character boundary. A value below 1 fails validation. |
| `macosunified.message_max_bytes` | int | `2048` | The most bytes of a macOS unified log message kept in the Body; a longer message is cut on a character boundary and gets `macos.message.truncated`. A value below 1 fails validation. |
| `cron.sources` | list of strings | empty | Exact `net.peer.ip` strings, no CIDR (an entry with `/` or an empty entry fails the config validation). When it is not empty, `cron.drop` drops only the records of a listed address that match the MAIL pattern or are exactly `)`, whatever their service. A record with no `net.peer.ip` is kept. Empty keeps the service rule below. |
| `cron.drop` | bool | `false` | Drops cron-claimed records, and records of a service named `/usr/sbin/cron` or ending in `cron`, whose text matches `MAIL \(mailed .* bytes of output but got status` or is a lone `)`. Off drops nothing. |
| `severity_from_line.services` | list | none | The `service.name` values whose records arrive with severity 0. A listed record with no severity takes the level token of its line; a record with a severity keeps it. An empty entry fails validation and the message names its position. |
| `normalize_severity_text` | bool | `false` | Upper-cases a non-empty `severity_text` of every record, then changes `WARNING` to `WARN`. An empty text and the severity number are untouched. It runs after the branches, so it also covers a text a branch or `severity_from_line` set. |
| `klog.year` | int | `0` | The year of the line; `0` takes it from the record time (klog lines carry month and day only). |
| `klog.static_pod_prefixes` | list | `kube-apiserver-`, `kube-controller-manager-`, `kube-scheduler-`, `etcd-` | Static pod name prefixes used to infer the node from the pod name. The list extends the built-in one. |
| `klog.level_overrides` | map | `I`, `W`, `E`, `F` to a level word | Replaces the level of a klog letter. An unknown level word fails validation. |
| `syslog.source_attribute` | string | `message` | The attribute that holds the raw line. |
| `syslog.set_hostname`, `set_service_name`, `map_severity`, `preserve_original`, `clean_body` | bool | `true` | Set `host.name` from the line, `service.name` from the tag, the severity from the priority, keep the raw line in `log.record.original`, replace the body with the message part. |
| `cisco.source_attribute` | string | `log.record.original` | The attribute that holds the raw line. |
| `cisco.set_hostname`, `clean_body`, `rewrite_messages`, `adjust_severity` | bool | `true` | Set `host.name` from `net.peer.name`, strip the syslog prefix, replace the body of IOS, switch, HP and WLC lines with the message part, set the severity. |
| `cisco.port_database_path` | string | empty | An optional YAML file of port aliases per host. |
| `cisco.access_point_downgrade` | list | built-in list | Message fragments of routine access point kernel lines, matched without case, that drop from WARN to INFO. The built-in list is `pmkr0 lookup` and `client roamed`. A non-empty list set here replaces it; an empty list keeps it. |
| `logrus.rewrite_messages`, `adjust_severity`, `parse_timestamp` | bool | `true` | Replace the body with the message plus the error, set the severity, set the record time from the line. |
| `postgres.rewrite_messages`, `extract_details`, `adjust_severity` | bool | `true` | Replace the body, write `DETAIL`, `STATEMENT`, `HINT` and `CONTEXT` as attributes, set the severity. |
| `redis.service_name` | string | `redis` | The `service.name` written when the resource has none. |
| `redis.set_service_name`, `preserve_original`, `rewrite_messages`, `adjust_severity` | bool | `true` | Write the service name, keep the raw line, replace the body, set the severity. |
| `redis.source_attribute` | string | empty (the body) | An attribute that holds the line. |
| `uvicorn.extract_http_fields`, `rewrite_messages`, `adjust_severity` | bool | `true` | Write the request fields, replace the body with `METHOD path status`, set the severity. |
| `nginx.service_name` | string | `nginx` | The `service.name` written when `set_service_name` is on. |
| `nginx.set_service_name`, `parse_timestamp` | bool | `true` | Write the service name, set the record time from the line. |
| `nginx.source_attribute` | string | empty (the body) | An attribute that holds the line. |
| `sentry.service_name` | string | `sentry` | The `service.name` written when `set_service_name` is on. |
| `sentry.set_service_name`, `parse_timestamp`, `preserve_original`, `extract_http_fields` | bool | `true` | Write the service name, set the record time, keep the raw line, write the request fields. |
| `sentry.source_attribute` | string | empty (the body) | An attribute that holds the line. |

The Windows event summaries, the `dn_contractions` list and the `fswatch` `roots` keys (`name`, `exclude`) are not options of this processor. They are described in [windows-edge.md](windows-edge.md).

## Container name

A resource with a non-empty `k8s.container.name` also gets `container.name` with the same value. This runs for every record, before the branches, and has no option. A resource without it is unchanged.

## Counters

| Metric | Attribute | Meaning |
|---|---|---|
| `otelcol_logshape_unmatched` | `source` (`log.source`, or `none`) | Records no branch claimed. |
| `otelcol_logshape_parse_failed` | `format` (the branch) | Records a branch claimed and could not parse, including a recovered panic. |
| `otelcol_logshape_sampled_out` | `format` (the branch) | Records a branch dropped: `autoscaler` rows with a count equal to the target, and with `cron.drop` on the `cron` mail records. |

All three are counters of records. The processor adds the counts of one batch at the end of the batch.

## Images

All six images list `logshape`: the gateway, the scrape collector, the Linux edge, the static Linux edge, the FreeBSD edge and the Windows edge. Which branches run in an image is set by configuration, not by the build. Size figures below are the release builds, 0.3.17 asset against 0.3.18 build, in bytes for linux/amd64 unless noted (the scrape collector row is the binary in the image). Sizes vary by a few bytes with the embedded commit. The 0.3.18 scrape collector also gains `hwmap`.

| Image | Lists `logshape` | Size 0.3.17 | Size 0.3.18 | Change |
|---|---|---|---|---|
| Gateway | yes | 217,952,418 | 228,860,064 | +5.00% |
| Scrape collector | yes | 156,709,026 | 157,282,466 | +0.37% |
| Linux edge | yes | 197,805,736 | 198,339,784 | +0.27% |
| Static Linux edge | yes | 196,468,898 | 197,001,378 | +0.27% |
| FreeBSD edge | yes | 176,554,156 | 177,074,348 | +0.29% |
| Windows edge | yes | 141,387,776 | 141,987,840 | +0.42% |

`logshape` alone adds 454,656 bytes to the gateway. The rest of the gateway growth is the flow log exporter and the NetFlow receiver, the Kubernetes observer and six application receivers.

The standalone processors it replaces (`klogprocessor`, `uvicornlogprocessor`, `logruslogprocessor`, `postgreslogprocessor`, `redislogprocessor`, `nginxlogprocessor`, `sentrylogprocessor`, `ciscologprocessor`, `syslogprocessor`) stay listed in the gateway manifest in 0.3.18, so existing gateway configs keep working. They are removed in the release after production validation, 0.3.19 at the earliest; the release date is set when that validation is done.

To use `logshape`, list it in the logs pipeline after the processors that join records and before the exporters, and remove from that pipeline the standalone processor of any format `logshape` now shapes. Keep one shaper for a format in a pipeline: two of them would shape the same line twice.

Run the same image tag and the same `logshape` configuration on every gateway that shapes logs. The same line then gives the same record in every deployment. Only the resource follows the account: `account_aliases` decides the display name.

## Names

- An attribute with an official OpenTelemetry name is written under that name.
- An attribute with no official name is `vstan.<branch>.<key>`: `vstan.cisco.facility`, `vstan.wifi.radio`, `vstan.postgres.detail`, `vstan.redis.role`, `vstan.sentry.view`, `vstan.nginx.device_type`, `vstan.uvicorn.status_text`, `vstan.k8s.controller`, `vstan.http.request.duration`, and `vstan.logrus.<key>` for the other keys of a logrus or zap line.
- The raw line goes to `log.record.original`, the logger or component name to the scope name, the process id to `process.pid`, the thread to `thread.id` or `thread.name`, the source location to `code.file.path`, `code.line.number` and `code.function.name`.
- These attributes are integers: `thread.id`, `process.pid`, `client.port`, `source.as.number`, `destination.as.number`, `file.size`, `code.line.number`.
- A renamed attribute is renamed in place. Nothing is written under both names and nothing is backfilled.
- The keys that retention rules use are never renamed: `log.source`, `flow.type`, `http.request.method`, SeverityNumber and Namespace.

Rename table (`shape/rename`): `file.size_final` to `file.size`; `real_address` to `client.address` and `client.port`; `common_name` to `user.name`; `interface` to `network.interface.name`; `client.mac` to `client.mac.address`; `client.ip` to `client.address`; `k8s.pod.phase` to `k8s.pod.status.phase`; `k8s.pod.restarts` to `k8s.container.restart_count`; `otelcol.component` and `otelcol.component.id` to `otel.component.name`; `original_message` to `log.record.original`; `flow.src_as` to `source.as.number`; `flow.dst_as` to `destination.as.number`; `winlog.user.identifier` to `user.id`; `winlog.process.pid` to `process.pid`; `winlog.process.thread.id` to `thread.id`; `aws.region` to `cloud.region`; `machine.type` to `host.type`; `host.display_name` to `host.name`; `gcp.project` to `cloud.account.id`. `winlog.computer_name` is dropped and `host.name` kept. The deprecated names `deployment.environment`, `rpc.system`, `rpc.service`, `rpc.response.status_code`, `event.name`, `code.filepath`, `code.lineno` and `code.function` are not written by the helpers.

## Severity

- A level in the line beats a level derived from the stream or the priority. A stderr or priority hint alone leaves the severity unset.
- An unknown level stays unset. No branch defaults to INFO.
- SeverityText and SeverityNumber come from one table, so they always agree.
- HTTP access lines: 5xx is ERROR, 4xx is WARN, the rest INFO.
- Level sources: the uvicorn prefix, `[LEVEL]` tags, logfmt `level=`, klog I, W, E and F, PostgreSQL LOG, WARNING and ERROR, Redis `.`, `-`, `*` and `#`, logrus, zap and slog `level`.
- With `normalize_severity_text` on, the text of every record is upper case and `WARNING` is `WARN`, whichever branch set it. The number does not change.
- A service listed in `severity_from_line.services` that sends records with severity 0 gets the level of the line, whichever branch claimed the record or none did. The step runs after the branches, so a severity a branch set is kept. It reads `log.record.original` when a branch kept the raw line, else the body.
  - The level is read from a `level=`, `lvl=` or `severity=` value, from a word in brackets or parentheses such as `[WARN]` or `(crit)`, or from the first word of the line, after a leading timestamp if there is one.
  - The first of these in the line decides. A first word that is not a level word is skipped, but a `level=` value or a bracketed word outside the level table, such as `level=chatty`, leaves the severity unset.
  - A level word in the middle of a sentence is not a token, so `the sync saw an error` stays unset.

## Bodies

The body is `[component] text` plus a few `key=value` pairs. Process ids, thread ids, timestamps, level tags and wrapper prefixes leave the body and become attributes. Access lines read `METHOD path status size`, with the verb in uppercase. The client is the first `X-Forwarded-For` entry and the proxy goes to `network.peer.address`; a line without one takes the peer as the client.

The body of a load balancer or bucket line holds no account, project or region, so the same line gives the same body in every deployment. Only the resource follows the account: `host.name`, `service.name` and `cloud.account.name` come from the account or project id and `account_aliases`. The `s3access` encoding does not write `cloud.account.id`. The scrape config must add it to those records (a resource attribute set by the receiver that reads the bucket); without it the `s3access` branch sets no `cloud.account.name`, and the body is unchanged.

## Row counts

Some sources send fewer records or different records after shaping:

- A Python or Java traceback that arrives as many records is merged into one ERROR record by `logrecombine`, and blank or whitespace-only records are dropped there.
- The wrapped fragments of a serial console line are glued into one record, and a record that holds only `\r\n` is dropped, when `logrecombine` runs with the glue options (see above). On the sample the rules were measured on, the glue removed about 6 percent of the serial records, and the bare lines were about 14 percent more.
- A Windows host that watches a synced folder sends far fewer `fswatch` records once the default exclusions apply. See [windows-edge.md](windows-edge.md).
- A record that `logshape` cannot claim or parse is not dropped. It leaves unchanged.
- The `autoscaler` branch drops most autoscaler rows whose node count equals the target, by `autoscaler.keep_ratio`. `otelcol_logshape_sampled_out` counts them.

The CHANGELOG lists each change of a count with its release.

## Known limits

- A Proxmox task log of tens of kilobytes stays one body; the processor sets no size cap.
- A serial console record that holds only `\r\n` keeps an empty body. The blank drop of `logrecombine` removes it when the pipeline sends the record through that processor first; with the glue options its `empty_patterns` do it.
- Only Python and Java traces are merged into one ERROR record with `exception.*`. A Go panic or a ClickHouse stack trace is joined by the gap rule but gets no severity or exception attributes.

## Changes from the old processors

- The body has no `[LEVEL]` or `[role]` tag; the level is in the severity.
- An unknown level is unset, where the old processors wrote INFO.
- The time of the line sets the record time. Redis and PostgreSQL times are read as UTC, CET or CEST; a PostgreSQL zone the processor does not know leaves the record time alone.
- `error` becomes `exception.message` (and `exception.type` for an error object), joined to the message with one colon.
- A logrus, zap or slog line whose time cannot be read is counted in `otelcol_logshape_parse_failed` and kept as it was. A line with no time is shaped.
- Number and boolean fields keep their type as attributes: `vstan.logrus.count` is an integer when the line has `"count":3`.
- The body of an IOS or switch line has no sequence number, device clock or `%FAC-SEV-MNEMONIC:` prefix; the old `ciscologprocessor` kept them. `charon` writes `thread.id` as an integer and a severity from the text, where `charonlog` wrote `ipsec.thread_id` as text and no severity.
- `client.ip` is `client.address`; `source.ip` is `source.address`; `http.response.body.bytes` is `http.response.body.size`; the nginx remote user is `user.name`; the browser OS of an nginx line is `user_agent.os.name`, not `os.name`.
- The `openvpnstatus` receiver writes `user.name`, `client.address`, `client.port` and `vstan.openvpn.*` in place of `common_name`, `real_address`, `bytes_received`, `bytes_sent` and `connected_since`, and marks a client shown as `UNDEF` with `unauthenticated`. The AS numbers of the netflow receiver are renamed by the `flow` branch, because that receiver is an upstream module.

## Migration from OTTL

Keep the OTTL blocks in deployed config until the replacement runs in production. The configuration keys named here are described in [Configuration](#configuration).

The edge collector copied the traceback of `full_message` to `stack_trace`, cut the text before the marker, and deleted `exception.stacktrace` before the record left the edge:

```yaml
processors:
  transform/traceback:
    log_statements:
      - context: log
        statements:
          # replaced by the logshape traceback rule
          - set(attributes["stack_trace"], attributes["full_message"]) where attributes["full_message"] != nil and IsMatch(attributes["full_message"], "(?s).*Traceback \\(most recent call last\\):.*")
          - replace_pattern(attributes["stack_trace"], "(?s)^.*?(Traceback \\(most recent call last\\):)", "Traceback (most recent call last):") where attributes["stack_trace"] != nil
          # remove this one: the attribute is now the output
          - delete_key(attributes, "exception.stacktrace")
```

Steps:

1. Remove the `transform/traceback` block and its entry in the pipeline. In particular remove the `delete_key` statement, or the attribute never reaches storage.
2. Keep `logshape` in the pipeline. It writes `exception.stacktrace` after the branches.
3. For traces that arrive as many records, set `traceback_join: true` on `logrecombine`.

Differences from the OTTL:

- The name `stack_trace` is no longer written. Queries that read it use `exception.stacktrace`.
- `full_message` is not changed.
- A trace that arrives split over records is joined by `logrecombine` and not by a branch, and only when `traceback_join` is on.

### Severity text

The collector used a `transform` processor to put severity text in upper case. Replace it with `normalize_severity_text: true`:

```yaml
processors:
  transform/severity_case:
    error_mode: ignore
    log_statements:
      - context: log
        statements:
          # replaced by normalize_severity_text
          - set(log.severity_text, ConvertCase(log.severity_text, "upper")) where log.severity_text != ""
          - set(log.severity_text, "WARN") where log.severity_text == "WARNING"
  logshape:
    normalize_severity_text: true
```

Remove the `transform/severity_case` block and its entry in the pipeline. Output is the same for every text. Both versions leave an empty text and the number alone.

### AWS dataset, account id and Lambda identity

Each of these blocks ran in a pipeline of its own:

```yaml
processors:
  transform/cloudtrail:
    log_statements:
      - context: log
        statements:
          - set(attributes["data_stream.dataset"], "aws.cloudtrail") where attributes["log.source"] == "cloudtrail"
  transform/elb:
    log_statements:
      - context: log
        statements:
          - set(attributes["data_stream.dataset"], "aws.elb")
  transform/s3access-dataset:
    log_statements:
      - context: log
        statements:
          - set(attributes["data_stream.dataset"], "aws.s3access")
  transform/s3access:
    log_statements:
      - context: log
        statements:
          - set(resource.attributes["cloud.account.id"], "<your-account-id>") where resource.attributes["cloud.account.id"] == nil
  transform/lambda:
    log_statements:
      - context: log
        statements:
          - set(attributes["log.source"], "aws.lambda")
          - set(attributes["data_stream.dataset"], "aws.lambda")
          - set(severity_number, SEVERITY_NUMBER_INFO) where severity_number == SEVERITY_NUMBER_UNSPECIFIED
          - set(severity_text, "INFO") where severity_number == SEVERITY_NUMBER_INFO and severity_text == ""
          - set(resource.attributes["cloud.provider"], "aws")
          - set(resource.attributes["cloud.region"], resource.attributes["aws.region"]) where resource.attributes["aws.region"] != nil
          - set(resource.attributes["faas.name"], resource.attributes["cloudwatch.log.group.name"])
          - replace_pattern(resource.attributes["faas.name"], "^/aws/lambda/", "")
          - set(resource.attributes["service.name"], resource.attributes["faas.name"]) where resource.attributes["faas.name"] != nil
```

Remove them and run `sourcetag` and then `logshape`:

```yaml
processors:
  sourcetag/aws:
    provider: aws
  logshape:
    aws_default_account_id: "<your-account-id>"
```

Differences from the OTTL: `cloud.account.id` is defaulted for CloudTrail, load balancer and Lambda records too, not only for S3 access; the processors also set `event.category` and `cloud.service.name`; and the `logshape` branches shape the record further. The `cloudtrail` branch sets the body, `service.name` from the event source and INFO on a row with no error code, and the `s3access` branch keeps the line in `log.record.original`.

### Gateway small items

```yaml
processors:
  transform/syslog_host:
    log_statements:
      - context: log
        statements:
          - set(resource.attributes["host.name"], attributes["net.peer.name"]) where attributes["net.peer.name"] != nil and (resource.attributes["host.name"] == nil or resource.attributes["host.name"] == "" or IsMatch(resource.attributes["host.name"], ":$"))
  filter/cron_mail:
    error_mode: ignore
    logs:
      log_record:
        - 'attributes["net.peer.ip"] == "192.0.2.7" and (IsMatch(body, "MAIL \\(mailed .* bytes of output but got status") or body == ")")'
  transform/container_name:
    log_statements:
      - context: log
        statements:
          - set(resource.attributes["container.name"], resource.attributes["k8s.container.name"]) where resource.attributes["k8s.container.name"] != nil
```

The address is an example. Remove the blocks and use these instances; `container.name` needs no option:

```yaml
processors:
  logshape:
    syslog:
      set_hostname: true
  # only in the pipeline of the firewall
  logshape/firewall:
    cron:
      drop: true
```

Differences from the filter, with `cron.sources` empty: `cron.drop` does not check `net.peer.ip`, so a MAIL line or a lone `)` from another host is dropped and the option applies to the whole pipeline it is configured in, so give it a pipeline of its own; it reads the text after the `cron: ` tag, so `cron: )` is dropped where the filter kept it; and it needs a cron `service.name` for a MAIL line with no tag, so that line from another service is kept where the filter dropped it. A lone `)` of any service is dropped, as the filter does. Set `sources: ["192.0.2.7"]` (the address of the filter) and the option drops and keeps what the filter does.

### Container log parsers

The edge container parsers for PostgreSQL, GoCD and litellm (a regular expression and a severity map each) were followed by one statement that built the HTTP body. The parsers:

```yaml
# The edge container parsers as the parity test runs them. A parser with `match` reads only
# the records that match; `ansi_strip` removes colour codes first; `body_from` moves one group to
# the body; `rename_http` copies the HTTP groups to their dotted names. `severity_map` is shared.
postgres:
  regex: '^(?P<log_timestamp>[\d\-]+\s[\d:\.]+)\s+(?P<timezone>\w+)\s+\[(?P<pid>\d+)\]\s+(?P<log_level>\w+):\s*(?P<log_message>.*)'
  body_from: log_message
gocd:
  regex: '^jvm\s+\d+\s+\|\s+(?P<log_timestamp>[\d\-]+\s[\d:,]+)\s+(?P<log_level>\w+)\s+\[(?P<component>[^\]]+)\]\s+(?P<class>[\w\.]+):(?P<line>\d+)\s+-\s+(?P<log_message>.*)'
  body_from: log_message
litellm_http:
  match: '^(INFO|DEBUG|WARNING|ERROR|CRITICAL):\s+\d'
  regex: '^(?P<log_level>\w+):\s+(?P<client_address>[\d\.]+):(?P<client_port>\d+)\s+-\s+"(?P<http_request_method>\w+)\s+(?P<url_path>\S+)\s+HTTP/[\d\.]+"?\s+(?P<http_response_status_code>\d+)'
  rename_http: true
litellm_app:
  match: '- LiteLLM:'
  ansi_strip: true
  regex: '^\d{2}:\d{2}:\d{2}\s+-\s+(?P<component>\w+):(?P<log_level>\w+):\s+(?P<source_file>[^:]+):(?P<source_line>\d+)\s+-\s+(?P<log_message>.*)'
  body_from: log_message
severity_map:
  debug: debug
  info: info
  statement: info
  log: info
  notice: info
  warn: warn
  warning: warn
  error: error
  fatal: fatal
```

The statement:

```yaml
processors:
  transform/http_body:
    log_statements:
      - context: log
        statements:
          - set(body, Concat([attributes["http.request.method"], " ", attributes["url.path"], " ", attributes["http.response.status_code"]], "")) where attributes["http.request.method"] != nil and attributes["url.path"] != nil and attributes["http.response.status_code"] != nil
```

Remove the parsers and the statement. The branches are on by default, so no option is needed:

```yaml
processors:
  logshape: {}
```

[Python traceback in `full_message`](#python-traceback-in-full_message) lists the differences from the parsers.

## Storage

The attributes of the logs tables stay in a string map; this release does not change that map or any table. Typed columns today are `HostName`, `Namespace` and `PodName`, with the `k8s.*` resource keys. The integer attributes listed above are stored as strings in the map. A typed column for an integer attribute is added only when a query needs one. The operator of each ClickHouse instance owns its table definition (the DDL owner): the logs table is `otel.otel_logs` on one kind of instance and `default.otel_logs` on the other, and this release changes neither.

## Registry check

The names the branches write were verified against the attribute pages of the OpenTelemetry semantic conventions registry, tag v1.45.0. No name in the lists below rests on memory. In the registry:

- `user_agent.original` is stable. `user_agent.name`, `user_agent.version` and `user_agent.os.name` exist (development). The nginx branch writes the browser OS as `user_agent.os.name`, not `os.name`, which is the host OS.
- `rpc.status_code` is stable. `rpc.response.status_code` and `rpc.grpc.status_code` are deprecated and point to it.
- These names exist: `client.address`, `client.port`, `network.peer.address`, `source.address`, `source.as.number`, `destination.as.number`, `user.name`, `user.id`, `process.pid`, `thread.id`, `thread.name`, `http.request.method`, `http.response.status_code`, `http.response.body.size`, `http.request.header.<key>`, `url.path`, `url.query`, `network.protocol.name`, `network.protocol.version`, `exception.type`, `exception.message`, `exception.stacktrace`, `code.file.path`, `code.line.number`, `code.function.name`, `log.record.original`, `cloud.account.id`, `cloud.region`, `host.name`, `host.type`, `network.interface.name`, `client.mac.address`, `k8s.container.restart_count`, `k8s.pod.status.phase`, `otel.component.name` and `file.size`.
- These are deprecated, with the successor named on the page: `deployment.environment`, `rpc.system`, `rpc.service`, `rpc.response.status_code`, `event.name`, `code.filepath`, `code.lineno` and `code.function`. `enduser.id` is deprecated too and has no successor, so the nginx remote user is written as `user.name`.

The last field of an Influx `[httpd]` line is microseconds. The InfluxDB 1.8 source (`services/httpd/response_logger.go`) computes it with `time.Since(start)/time.Microsecond`, to match the Apache `%D` format.

## Deprecated names in the code

A source check (`sourcecheck_test.go` in the processor) reads every non-test Go file of this repository, leaves out upstream modules, and fails when a file holds one of the deprecated names above. Three standalone processors still write `code.filepath`: `ciscologprocessor`, `klogprocessor` and `logruslogprocessor`. They stay in the manifests until their branch runs in production and are on an explicit allow list in the test. Nothing else writes a deprecated name.

To list the deprecated names stored in ClickHouse, run this query on each instance:

```sql
SELECT k, count() AS n
FROM otel.otel_logs ARRAY JOIN mapKeys(LogAttributes) AS k
WHERE Timestamp > now() - INTERVAL 1 DAY
  AND k IN ('deployment.environment', 'rpc.system', 'rpc.service', 'rpc.response.status_code',
            'event.name', 'code.filepath', 'code.lineno', 'code.function')
GROUP BY k ORDER BY n DESC
```

## Fixtures and benchmarks

`testdata/samples/<format>.txt` holds sample lines of each text format, with documentation-range addresses and no host, account or secret. `testdata/samples-keyed/<branch>.jsonl` holds one JSON record per line for the branches that claim by attributes (`flow`, `gcplb`, `awselb`, `s3access`, `gcpiap`, `gcpaudit`, `eksaudit`, `cloudtrail`, `openvpn`, `pbs`, `pve`, `serialconsole`, `stderrhint`, `charon`, `qulogd`); each record says if it is `real` (a layout quoted from a capture, with names replaced) or `invented` (written from the format description).

Every sample file starts with one marker line. A text sample has `# provenance: real`, `# provenance: invented` or `# provenance: partly real; real lines: 1, 3-4`, where the numbers count the sample lines and not the comments, and a `# evidence:` sentence that names the quote or says the lines are written from the format. A keyed file has the same marker, with `real records:` and the record numbers in place of `real lines:`, and its per-record `provenance` fields must agree with it. A line is real only when it was captured, with names and addresses replaced; every other line is invented, and a line with no evidence counts as invented. A test fails on a missing, doubled, unknown or inconsistent marker. The text samples are 4 real, 13 partly real and 18 invented; the keyed files are 0 real, 2 partly real and 10 invented.

A test runs every sample through its own branch and through the full table, checks that no other branch takes it, that severity text and number agree, that integer attributes are integers and that no deprecated name is written. A scrub test fails on private addresses, account numbers, e-mail addresses, internal domain suffixes and secrets. `go test -bench Formats` runs 1000-record batches per format.

## Detection cost

`gate.go` lists, for each branch, what its claim needs: a first byte, a minimum length, bytes at fixed positions, required text, a `log.source` value or an attribute key. A record is offered only to the branches whose gate admits it, in the order of the table, so the first claim still wins. A branch with no gate entry is offered every record. A new branch works without one, and costs a claim call per record until its gate is written. A gate must admit everything its branch claims; `TestGate_EveryClaimIsAdmittedAndTheFirstClaimIsTheLinearOne` checks this on every sample line, its variants and the odd inputs of the robustness test. `go test -bench ConsumeUnmatched` measures a batch no branch claims.

## Cost per format

`logshape` costs 1.01 to 1.74 times the block it replaces for each record, depending on the format. The table compares the whole `logshape` table, as it ships, with the standalone processor that handled the same lines before. For `cloudtrail` the block is the OTTL block of the scrape collector, and the `logshape` side includes the source tagger that runs before it.

| Format | Replaced block | Block, ns per record | `logshape`, ns per record | Ratio | One branch alone | Allocations, block to `logshape` |
|---|---|---|---|---|---|---|
| `klog` | `klogprocessor` | 6,908 | 6,961 | 1.01 | 1.01 | 28.4 to 35.9 |
| `nginx` | `nginxlogprocessor` | 15,364 | 16,886 | 1.10 | 1.02 | 34.5 to 39.8 |
| `cloudtrail` | OTTL block | 2,358 | 2,682 | 1.14 | 0.82 | 24.2 to 21.3 |
| `cisco` | `ciscologprocessor` | 10,139 | 11,916 | 1.18 | 1.08 | 22.3 to 29.2 |
| `logrus` | `logruslogprocessor` | 5,056 | 6,265 | 1.24 | 1.12 | 38.9 to 41.9 |
| `sentry` | `sentrylogprocessor` | 4,937 | 6,604 | 1.34 | 1.17 | 20.0 to 23.1 |
| `postgres` | `postgreslogprocessor` | 1,884 | 2,664 | 1.41 | 1.34 | 11.2 to 11.0 |
| `redis` | `redislogprocessor` | 1,872 | 2,770 | 1.48 | 1.41 | 13.6 to 13.0 |
| `syslog` | `syslogprocessor` | 3,128 | 5,132 | 1.64 | 1.13 | 15.7 to 17.1 |
| `uvicorn` | `uvicornlogprocessor` | 1,975 | 3,440 | 1.74 | 1.73 | 13.2 to 18.4 |

The ratio is the `logshape` time divided by the block time. The column "One branch alone" is the same ratio with only that branch enabled, so it leaves out the checks of the other branches. A ratio above 1 means the same batch takes that much longer in `logshape`. A ratio of 1.5 on a block that takes 2 microseconds per record adds 1 microsecond per record, which is 1 millisecond per 1,000 records.

How the figures were made:

- The command is `cd test/bench && go test -run=NONE -bench='LogshapeVsBlock|LogshapeCloudTrail' -benchmem -benchtime=300x -count=10 .`
- Each figure is the median of 10 runs (n=10). A run times a batch of 1,000 records. A fresh copy of the batch is made for each iteration, outside the timer. Nanoseconds per record are the time of the batch divided by 1,000, and allocations are the allocations of the batch divided by 1,000.
- The records are the sample lines of `testdata/samples`, one file for each format, cycled to 1,000 records. A file holds 1 to 8 lines, so a format with few lines is a narrow input.
- Go 1.26.8 on macOS, x86-64. The machine was not idle (load average 8 to 15), so read the ratios, not the absolute times.
- For `nginx`, `sentry` and `logrus` the block runs with the options that `logshape` turns on (timestamp parsing, and keeping the original line for `sentry`), so both sides do the same work. With the default options the block is a little faster than in the table.

What does not compare like for like:

- The `uvicorn` block handles 3 of the 5 sample lines and leaves the other 2 unchanged. `logshape` shapes all 5, so part of its extra time is work the block does not do.
- For `cloudtrail` the `logshape` side runs two processors, the source tagger and the `cloudtrail` branch, against one OTTL block.
- Formats with no block in the repository (`flow`, `openvpn`, `awselb`, `s3access`, `gcplb`, `gcpiap`, `gcpaudit`, `eksaudit`, `serialconsole`, `stderrhint`, `pbs`, `pve`) are not in the table.

For the two formats whose block takes about 1.9 microseconds per record (`redis` and `postgres`), `logshape` adds about 0.8 to 0.9 microseconds per record. Part of that is the same on every format: a branch works on a copy of the record, and the output is regrouped by resource. The share is large for a cheap block and small for an expensive one, which is why `klog` and `nginx` come out near 1.0.
