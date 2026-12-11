# identity processor

Sets `service.name` and `host.name` on the metrics of one contrib `snmp` receiver, from a table keyed by receiver id. It is not `identityfill`, which fills empty identity attributes on logs from other record fields.

Contrib `snmp` data carries no receiver id, so each `snmp` receiver gets its own metrics pipeline with its own `identity` instance, and `receiver_id` names the receiver. All instances read the same table file.

## Config

| Option | Default | Meaning |
|---|---|---|
| `table_file` | empty | YAML list of rows, read once at start. A missing file, an empty key, a repeated key or a row with an unknown key fails the start; the error names the file, the row and the key. An empty file and `[]` are empty tables. |
| `receiver_id` | empty | The row of this instance. Both options are required. |

One instance:

```yaml
processors:
  identity/switch-a:
    table_file: /etc/otelcol/identity.yaml
    receiver_id: switch-a
```

Row keys: `receiver_id`, `service_name`, `host_name`. A non-empty value replaces the attribute on every resource; an empty one leaves it alone. An id with no row leaves the data unchanged. The names and addresses in the examples below are invented.

```yaml
- receiver_id: switch-a
  service_name: net-switch
  host_name: switch-a.example
```

## Migration from OTTL

The `identity` table is keyed by `receiver_id` and read through the common lookup loader
(`shape/lookup`), once at start. The OTTL this replaces, one block per receiver:

```yaml
processors:
  transform/switch-a:
    metric_statements:
      - context: resource
        statements:
          - set(attributes["service.name"], "net-switch")
          - set(attributes["host.name"], "switch-a.example")
  transform/printer-b:
    metric_statements:
      - context: resource
        statements:
          - set(attributes["service.name"], "net-printer")
          - set(attributes["host.name"], "printer-b.example")
```

The same values as rows of the table file `identity.yaml`:

```yaml
- receiver_id: switch-a
  service_name: net-switch
  host_name: switch-a.example
- receiver_id: printer-b
  service_name: net-printer
  host_name: printer-b.example
```

Layout with the processor, one pipeline per `snmp` receiver:

```yaml
receivers:
  snmp/switch-a: { endpoint: "udp://192.0.2.10:161" }
  snmp/printer-b: { endpoint: "udp://192.0.2.11:161" }
processors:
  identity/switch-a: { table_file: /etc/otelcol/identity.yaml, receiver_id: switch-a }
  identity/printer-b: { table_file: /etc/otelcol/identity.yaml, receiver_id: printer-b }
service:
  pipelines:
    metrics/switch-a: { receivers: [snmp/switch-a], processors: [identity/switch-a, batch], exporters: [otlp] }
    metrics/printer-b: { receivers: [snmp/printer-b], processors: [identity/printer-b, batch], exporters: [otlp] }
```

Keep the OTTL blocks in deployed config until the processor runs in production.

### Receiver options

The `ipmi`, `ipp` and `pve` receivers take the same two values directly as `service_name` and
`host_name`. Each is written to the resource of every metric (and, for `pve`, log) the receiver sends,
replacing any value. Unset, nothing changes. A `host_name` applies to every device of the receiver, so
use one receiver instance per device that needs its own. The OTTL the options replace:

```yaml
processors:
  transform/ipmi:
    metric_statements:
      - context: resource
        statements:
          - set(attributes["service.name"], "ipmi")
          - set(attributes["host.name"], "bmc-1-bmc")
  transform/ipp:
    metric_statements:
      - context: resource
        statements:
          - set(attributes["service.name"], "ipp")
          - set(attributes["host.name"], "printer-1")
  transform/pve:
    metric_statements:
      - context: resource
        statements:
          - set(attributes["service.name"], "pve")
    log_statements:
      - context: resource
        statements:
          - set(attributes["service.name"], "pve")
```

The receivers with the options:

```yaml
receivers:
  ipmi:
    service_name: ipmi
    host_name: bmc-1-bmc
    bmcs:
      - name: bmc-1
        address: 192.0.2.20
        username: ${env:IPMI_USERNAME}
        password: ${env:IPMI_PASSWORD}
        vendor: supermicro
        cipher_suite: 3
  ipp:
    service_name: ipp
    host_name: printer-1
    printers:
      - name: printer-1
        endpoint: ipp://192.0.2.50:631/ipp/print
  pve:
    service_name: pve
    base_urls: ["https://pve.example.com:8006"]
    resources:
      enabled: true
      token_id: ${env:PVE_TOKEN_ID}
      token_secret: ${env:PVE_TOKEN_SECRET}
```
