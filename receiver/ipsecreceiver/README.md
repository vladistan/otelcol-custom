# IPsec receiver (`ipsec`)

Reads strongSwan IKE SA and child SA state and emits metrics. It is
read-only and Linux-oriented: the Unix socket and the `ipsec` binary exist
there, and it is listed in the Linux edge manifests only. The code is plain
portable Go and vets cleanly for linux, darwin, freebsd and windows, so it
needs no build tags. Status: development.

## Sources

1. The vici socket (`vici_socket`). The receiver registers for `list-sa`
   events, sends one `list-sas` command and reads the events until the
   response. It sends no other command.
2. When the socket cannot be opened (missing, refused, permission denied) and
   `fallback` is on, it runs `<ipsec_command> statusall` and parses the
   strongSwan 5.8 text. The command runs without a shell, with the one fixed
   argument `statusall`, under `timeout`, with its output capped at 4 MiB.
   A protocol error on an open socket does not trigger the fallback.

`statusall` gives ages and times in whole units (seconds up to days), so its
values are coarser than vici. It gives no install time, so its counters start
when the receiver started.

Only the `Security Associations` block of the text is read, so the
`Routed Connections` block gives no series. A child SA belongs to the IKE SA
listed above it, also when their names differ.

## Configuration

```yaml
receivers:
  ipsec:
    collection_interval: 60s
    vici_socket: /var/run/charon.vici
    fallback: true          # parse `ipsec statusall` when the socket is unavailable
    ipsec_command: ipsec    # absolute path or PATH lookup
    timeout: 10s            # one vici exchange or one command run
```

## Permissions

Run as root or as a member of the group that owns the vici socket. The
`statusall` fallback needs the same rights on the stroke socket, which is
root only by default.

## Resource and hosts

The receiver sets no resource attributes. As for the other edge receivers,
the host comes from the edge pipeline: run `resource_detection` (the `system`
detector) before the exporter, as `test/configs/edge-ipsec.yaml` does, and it
adds `host.name`. The hosts in scope are the strongSwan 5.8 stroke hubs in
the cloud and in the lab.

## Metrics

| Name | Type | Unit | Attributes |
|---|---|---|---|
| `ipsec.ike_sa.state` | gauge, value 1 | 1 | `ipsec.connection`, `ipsec.ike_sa.id`, `ipsec.state`, `ipsec.ike_version` |
| `ipsec.ike_sa.age` | gauge | s | `ipsec.connection`, `ipsec.ike_sa.id` |
| `ipsec.ike_sa.rekey_in` | gauge | s | same |
| `ipsec.ike_sa.reauth_in` | gauge | s | same |
| `ipsec.ike_sa.events` | sum, monotonic | {event} | `ipsec.connection`, `ipsec.event` (`established`, `deleted`) |
| `ipsec.connection.child_sas.installed` | gauge | {sa} | `ipsec.connection` |
| `ipsec.child_sa.state` | gauge, value 1 | 1 | connection, IKE SA id, `ipsec.child_sa.name`, `.id`, `.reqid`, `ipsec.state` |
| `ipsec.child_sa.io` | sum, monotonic | By | child SA attributes without state, `network.io.direction` |
| `ipsec.child_sa.packets` | sum, monotonic | {packet} | same |
| `ipsec.child_sa.last_use` | gauge | s | same; seconds since the last packet |
| `ipsec.child_sa.rekey_in` | gauge | s | child SA attributes without state |

The state is the attribute `ipsec.state`, and the series is 1 for every SA
present. Values are lowercase:

- IKE SA: `established` for ESTABLISHED, REKEYING and REKEYED; `connecting`
  for CONNECTING, CREATED and PASSIVE. An SA in DELETING or DESTROYING has no
  series.
- Child SA: `installed` for INSTALLED, UPDATING and REKEYING; `connecting`
  for CREATED, ROUTED, INSTALLING and RETRYING. A child SA in REKEYED,
  DELETING, DELETED or DESTROYING, or in an unknown state, has no series.

A half-established SA (IKE SA `connecting`, no child SA) gives the IKE SA
state series and no child SA series, so no byte or packet series either.

`ipsec.connection.child_sas.installed` counts child SAs in state INSTALLED per
connection, so duplicates with one `reqid` show as a count above one. A
connection with an IKE SA and no child SA reports 0.

`ipsec.ike_sa.events` counts IKE SAs that appeared or vanished between two
good reads. The first good read is the baseline, and a failed read counts
nothing. An SA that comes and goes between two reads is missed. A rekey that
gives the SA a new id counts as one establish and one delete.

## No data and failures

There is no source series. When the read works and no SA exists, the receiver
emits nothing. When both sources fail it emits nothing and logs one warning
per change of reason: `socket_missing`, `permission_denied`, `socket_refused`,
`timeout`, `socket_error`, `command_missing`, `command_failed`,
`output_too_large` or `protocol`. The reason is a fixed word, never text from
the source. When the vici socket is missing or unreadable, the receiver logs
one warning for the outage, then reads `statusall` if `fallback` is on; the
warning repeats only after vici has worked again. With `fallback` off it emits
nothing.

## Counters

Child SA byte and packet counters start at the install time when the source
gives it (vici), else when the receiver started. The receiver remembers the
last value of each series. A value below the previous one restarts the sum:
the start timestamp moves to the poll time and no negative delta is emitted.
A series that disappears is forgotten.

## Read-only and no secrets

The receiver opens the socket and runs `statusall`, nothing else. It reads
only a fixed list of fields from the reply, drops any vici key that looks
secret (names with secret, psk, passw, private, token or a `key` word), and
never logs or emits raw output.
