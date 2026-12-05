# TCP state receiver (`tcpstate`)

Counts the TCP sockets of the host by state and reports how much of the
ephemeral port range they use. It reads in process, runs no command and needs
no root. Status: development.

## Sources

- Linux: `/proc/net/tcp`, `/proc/net/tcp6` (may be missing when IPv6 is off)
  and `/proc/sys/net/ipv4/ip_local_port_range`.
- macOS: the kernel socket list `net.inet.tcp.pcblist_n` and the values
  `net.inet.ip.portrange.first` and `.last`, read with sysctl.
- Other systems: the receiver logs one warning and emits nothing. It is not in
  the Windows or FreeBSD edge manifests.

## Metrics

| Metric | Type | Unit |
|---|---|---|
| `system.network.tcp.connections` | gauge | `{connection}` |
| `system.network.tcp.ephemeral.range` | gauge | `{port}` |
| `system.network.tcp.ephemeral.in_use` | gauge | `{port}` |
| `system.network.tcp.ephemeral.available` | gauge | `{port}` |

`system.network.tcp.connections` has one point per `state`: `established`,
`syn_sent`, `syn_recv`, `fin_wait1`, `fin_wait2`, `time_wait`, `close`,
`close_wait`, `last_ack`, `listen`, `closing`. A state with no socket has the
value 0. The kernel state `NEW_SYN_RECV` of Linux counts as `syn_recv`.
`unknown` has a point only while a socket is in a state the receiver does not
know.

`in_use` is the number of ports of the range that are the local port of a
socket, in any state, over IPv4 and IPv6. A port that two sockets use counts
once. `available` is `range` minus `in_use`.

## Failures

An unreadable range gives no `range`, `in_use` or `available` point. An
unreadable socket table gives no connection point, no `in_use` and no
`available`; `range` stays. Each failure logs one warning until the read works
again.

The receiver reads at most 64 MiB of `/proc/net/tcp` and of `/proc/net/tcp6`. A
longer table is cut after its last whole line, the counts cover the part that
was read, and one warning is logged until a read fits again. A range file
larger than 4 KiB counts as unreadable.

## Configuration

```yaml
receivers:
  tcpstate:
    collection_interval: 60s   # default; must be positive
```
