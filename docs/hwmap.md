# hwmap processor

The `hwmap` processor renames metrics and reshapes their points by rules in the collector config. It exists for sources that give raw numbers and texts, such as SNMP tables, and for which the target names (`hw.temperature`, `hw.status`, `hw.fan.speed`) are a mapping table, not code. A new mapping needs a config change and no rebuild.

It is in the scrape image (`otelcol-scrape`) only. It does nothing until a metrics pipeline lists it, and with no `rules` it passes every point through untouched. It never runs a command.

## What a rule does

A rule picks the points of one metric, then:

1. renames the metric to `target`;
2. multiplies the value by `scale`, or drops the point when it equals `drop_when_value`;
3. or, for a `status` rule, turns the value or an attribute into `hw.status` points;
4. or, for an `enum_gauge` rule, turns the value or an attribute into one point that is 1 or 0;
5. or, for a `bitmask` rule, turns an integer into one point per set bit;
6. or, for a `count` rule, counts the points that share an attribute value;
7. sets `hw.type`, `hw.id` and `hw.name`, fixed attributes and resource attributes;
8. for each `also` entry, makes one more output from the same point.

The type stays the same: a gauge leaves as a gauge, a sum as a sum with its temporality and monotonic flag. Both timestamps of every point are kept. The first rule of a metric that matches a point takes it, in config order.

## Config

```yaml
processors:
  hwmap:
    rules:
      - name: disk-temperature        # unique; named in errors
        match:
          metric: snmp.disk.temperature.milli
          attributes:                 # optional; key must be present
            disk.kind: ssd            # a non-empty value must also be equal
        target: hw.temperature
        unit: Cel
        scale: 0.001
        drop_when_value: 0
        labels:
          hw.type: physical_disk
          hw.id: "HDD{disk.slot}"
          hw.name: "{disk.descr}"
        index_names:
          attribute: entity.index
          names: {"1001": "Board A"}
        constants:
          hw.limit_type: high.critical
        resource:
          hw.vendor: Example
          hw.model: Model 1
```

| Key | Meaning |
|---|---|
| `name` | Unique name of the rule. |
| `match.metric` | Name of the source metric. |
| `match.attributes` | Attribute keys the point needs. An empty value means the key must exist; a value must also be equal. The keys are yours: nothing about them is fixed. |
| `target` | Name of the metric the points leave as. |
| `unit` | Unit of the target. One of `Cel`, `W`, `V`, `A`, `By`, `1`, `rpm`, `s`, `ms`, `Hz`, `{error}`, `{packet}`, `By/s`, or any counted unit in curly braces such as `{impression}`, `{sheet}` or `{count}` (letters, digits, `_`, `.` and `-` inside). Empty keeps the unit of the source (`1` for a status, `enum_gauge`, `bitmask` or `count` rule). A plain unit outside the list, such as `J`, `bit/s` or `impression`, fails the config load and is added when a mapping needs it. |
| `scale` | A finite factor above 0; the value is multiplied by it and leaves as a double. Without it an integer stays an integer. With a `scale` and no `unit` the metric keeps the unit of the source, so set `unit` whenever the factor changes it. |
| `drop_when_value` | A point equal to this number is dropped. No count is raised. Use it for an unset threshold of 0. |
| `labels` | Point attributes from templates. `{key}` takes the value of the source attribute `key`. A template whose attribute is missing leaves that label off. |
| `index_names` | `hw.id` is the value of `attribute`; `hw.name` is looked up in `names` and falls back to the index. For sensors that have no name over SNMP. |
| `constants` | Fixed attributes, set on every emitted point as literal text. |
| `resource` | Fixed attributes (`hw.vendor`, `hw.model`) set on the resource of the batch that holds an emitted point. |
| `status` | See below. |
| `enum_gauge` | See below. A rule has `status` or `enum_gauge`, not both. |
| `also` | A list of more outputs from the same source point. See below. |

Later steps win: source attributes, then the index name, then labels, then constants.

Factors in use: millidegrees Celsius to `Cel` 0.001, milliwatts to `W` 0.001, `KiBy` to `By` 1024, percent to a ratio 0.01, units of 0.1 W to `W` 0.1, centiseconds to `s` 0.01, Mbit/s to `By/s` 125000 (an interface speed of 0 stays 0).

## Status rules

A status rule turns a state into one point per listed state: `hw.status` is 1 for the state the device is in and 0 for every other state of the list, each point with the attribute `hw.state`.

```yaml
status:
  source: value          # value (default) or attribute
  attribute: smart       # the attribute that holds the state when source is attribute
  states: [ok, degraded, failed]   # default
  map:
    "1": ok
    "2": degraded
    "5": drop            # no point for this value
  default_state: degraded   # for a text that is not in the map
  state_attribute: hw.state    # default
  raw_attribute: hw.status.raw # default
```

- A value of `drop` in `map` gives no point and no count (a sensor that is not present).
- With a `default_state`, an unlisted text takes that state and the original text goes in `hw.status.raw` on every point of the group.
- With no `default_state`, an unlisted text leaves the point unchanged.
- Each unlisted text is counted per point in `otelcol_hwmap_unmapped_states{rule}` and logged once per value. After 1024 different values it logs one line and counts only.
- A numeric value is written as an integer for the lookup, so a double of 2.0 matches the key `"2"`.

## Enum gauge rules

An `enum_gauge` rule turns a state into one gauge point per source point: 1 when the raw state is in `on`, 0 for any other state. The raw state stays on every point as an attribute. Use it where a state is a plain up or down, as `hw.network.up`. A status rule gives one point per listed state with `hw.state`, and an `enum_gauge` rule does not change that.

```yaml
enum_gauge:
  source: value                      # value (default) or attribute
  attribute: link.state              # the attribute that holds the state when source is attribute
  on: ["1"]                          # the raw states that give 1
  state_attribute: hw.network.oper_state   # default hw.state
  names:                             # optional: the text kept in state_attribute for each raw state
    "1": up
    "2": down
```

- The point is a gauge and an integer, whatever the type of the source. The unit is `1` unless the rule sets one.
- Every `on` entry must be in `names` when `names` is set.
- With `names`, a raw state that is not listed gives 0, keeps the raw text in the state attribute, and is counted in `otelcol_hwmap_unmapped_states{rule}` and logged once per value. With no `names`, every state is kept as read and none is counted.
- A numeric value is written as an integer for the lookup, as in a status rule.
- A point with no `attribute` (source `attribute`) is not mapped: it passes unchanged and is counted in `otelcol_hwmap_unmapped_points`.

## Also outputs

An `also` entry makes one more output from the same source point as its rule. It has its own `target` (required), `unit`, `scale`, `labels`, `index_names`, `constants`, and either `status` or `enum_gauge`. The match, the drop value and `resource` stay with the rule. With neither `status` nor `enum_gauge`, the entry copies the value, times `scale`.

- Every output keeps the metric type of the source (a sum stays a sum with its temporality and monotonic flag; a `status` or `enum_gauge` entry gives what its own kind gives) and both timestamps.
- Source attributes are copied to each output; an entry adds only its own labels and constants.
- A point the rule drops by `drop_when_value`, or leaves unmapped, gives no `also` output. A `drop` map entry of the rule consumes the point and the `also` entries still run.
- An `also` entry whose state text is not in its map is counted in `otelcol_hwmap_unmapped_states{rule}` as `<rule>.also#<n>`.
- `Validate` fails an entry with no `target`, and any other fault of an entry, with the rule name and `also[n]`.

Example (invented sample, not a capture): a QNAP disk table has one status column with the text `Ready`, `Warning`, `Error` or `No Disk`. The rule gives `hw.status` with `hw.state`, and the `also` entry gives `hw.presence`, 1 for any state with a disk in the bay.

```yaml
rules:
  - name: qnap.disk.status
    match: {metric: snmp.disk.status}
    target: hw.status
    labels: {hw.type: disk, hw.id: "{disk.index}"}
    status:
      source: attribute
      attribute: disk.status.text
      map: {Ready: ok, Warning: degraded, Error: failed, "No Disk": drop}
    also:
      - target: hw.presence
        labels: {hw.type: disk, hw.id: "{disk.index}"}
        enum_gauge:
          source: attribute
          attribute: disk.status.text
          on: [Ready, Warning, Error]
```

A point with the text `Warning` leaves as three `hw.status` points (`hw.state` ok 0, degraded 1, failed 0) and one `hw.presence` point of 1 with `hw.state=Warning`.

## Bitmask rules

A `bitmask` rule turns an integer into one point per set bit. Each point is a gauge of value 1 and carries the bit name in the state attribute. A value of 0 gives no point. The source point is consumed.

```yaml
bitmask:
  state_attribute: printer.error.state   # default hw.state
  bits:                                   # bit index (0 is the value 1) to name
    "0": lowPaper
    "1": noPaper
    "5": jammed
```

- A set bit with no name gives no point. It is counted in `otelcol_hwmap_unmapped_bits{rule}` and logged once per rule and bit.
- A value that is negative, not a whole number or 2^62 or more passes unchanged and is counted in `otelcol_hwmap_unmapped_points`.
- `octets: 1` or `octets: 2` (default 0) reads the value as the big-endian integer of that many octets and counts the index from the high bit of the first octet, as RFC 3805 numbers the bits of an octet string. Indexes then run from 0 to 7 or 0 to 15, and a value of 2^8 or 2^16 or more passes unchanged and is counted in `otelcol_hwmap_unmapped_points`. Without it, index 0 is the value 1. Without `from_attribute` the rule reads an integer point value.
- The names are config. For `printer.error` (hrPrinterDetectedErrorState, RFC 3805) the bit names are, from bit 0: `lowPaper`, `noPaper`, `lowToner`, `noToner`, `doorOpen`, `jammed`, `offline`, `serviceRequested`, `inputTrayMissing`, `outputTrayMissing`, `markerSupplyMissing`, `outputNearFull`, `outputFull`, `inputTrayEmpty`, `overduePreventMaint`. The bit index is that of the integer the SNMP receiver gives; check it against a real sample before use, because the MIB numbers the bits of an octet string from the high bit.
- `printer.error` bit order: the layout above (octet 1 from the high bit: `lowPaper` to `serviceRequested`; octet 2 from the high bit: `inputTrayMissing` to `overduePreventMaint`) comes from RFC 3805 and is NOT yet verified on a device. The lab printer sends one octet, `0x00` (no bit set), so no set bit was ever seen. Use `octets: 2` with these names only once a real error value confirms the order.
- `printer.input.status` (prtInputStatus): only the value 0 (no condition, so no point) is verified, on both trays of the lab printer. No bit table is shipped for it.

- `from_attribute: <name>` reads the flags from a resource attribute (if the resource has none of that name, from a point attribute) instead of the point value. The attribute holds raw octets, 1 or 2, or exactly `octets` when that is set. The octets are big-endian and index 0 is the high bit of the first octet, as with `octets`. With no `octets`, indexes run from 0 to 15. Set bits give points exactly as for an integer value: state attribute, value 1, an unnamed set bit counted in `otelcol_hwmap_unmapped_bits{rule}`, no point for zero.
- The bytes are used as they are, with no text conversion. A missing attribute or a wrong length gives no point and is counted in `otelcol_hwmap_unmapped_points`; the carrier point then passes unchanged. When the attribute is read, the carrier point is consumed, as for an integer value, and the raw attribute is not copied to the output points.

### Printer error state from an SNMP octet string

hrPrinterDetectedErrorState is an octet string of 1 or 2 octets. The contrib `snmp` receiver cannot make it a metric value, but it can carry the column as an indexed resource attribute: each printer index gets a resource whose attribute is that index's octet string, and a numeric column metric attached to the same attribute is the carrier. Give the column OID `1.3.6.1.2.1.25.3.5.1.2` as the resource attribute's `oid`. A `scalar_oid` is not usable here: the receiver refuses a resource attribute `scalar_oid` that does not end in `.0`, and this OID is indexed. The shape below follows the receiver's config rules; the lab test used the same column OID. Example only, with an invented endpoint:

```yaml
receivers:
  snmp/printer:
    endpoint: udp://192.0.2.10:161
    resource_attributes:
      printer.error.raw:
        oid: "1.3.6.1.2.1.25.3.5.1.2"          # column OID: its value for each index
    metrics:
      snmp.printer.status:                      # any numeric column works as the carrier
        unit: "1"
        gauge: {value_type: int}
        column_oids:
          - oid: "1.3.6.1.2.1.25.3.5.1.1"
            resource_attributes: [printer.error.raw]
```

```yaml
- name: printer.error
  match: {metric: snmp.printer.status}
  target: printer.error
  bitmask:
    from_attribute: printer.error.raw
    state_attribute: printer.error.state
    bits: {"0": lowPaper, "1": noPaper, "5": jammed}
```

The carrier metric is consumed by this rule, as every bitmask source point is. To keep the status as well, read it with another metric name or a second receiver block. The rule needs one carrier point for each resource.

- The attribute value is the raw bytes: `80 00` on the wire is the bytes 0x80 0x00. Such bytes are not valid UTF-8. The data is intact in the pipeline and in ClickHouse, but a text rendering, such as a debug exporter or a string function, may show U+FFFD. Query the attribute with `hex()`.
- The bit order follows the RFC 3805 layout and was not verified on a printer that reported a set bit (see below).

## Count rules

A `count` rule groups the points of its metric by one attribute and emits one gauge point per value, holding the number of points with that value. Use it for a table of alerts counted by `severity`.

```yaml
- name: printer.alert.count
  match: {metric: snmp.printer.alert}
  target: printer.alert.count
  unit: "{alert}"
  count: {attribute: severity}
  labels: {hw.type: printer}
```

- The groups are per resource and scope of one batch. The emitted point has the group value in the attribute, the labels and constants of the rule rendered from the first point of the group, and the timestamps of that point. Other attributes of the source points do not leave. A value with no points gives no point.
- A point without the attribute passes unchanged and is counted in `otelcol_hwmap_unmapped_points`.

## Interface, uptime and Wi-Fi rules

The sample config holds these rules. They are config only, except for the enum gauge above. The interface index and name are the point attributes `interface.index` and `interface` of the snmp receiver config; a point with no name gets no `hw.name` and keeps `hw.id`.

| Source metric | Target | Unit | Attributes added |
|---|---|---|---|
| `snmp.interface.in.bytes`, `out.bytes` | `hw.network.io` (cumulative sum) | `By` | `network.io.direction` `receive` or `transmit` |
| `snmp.interface.in.errors`, `out.errors` | `hw.errors` (cumulative sum) | `{error}` | the direction and `error.type` `interface` |
| `snmp.interface.in.packets`, `out.packets` | `hw.network.packets` (cumulative sum) | `{packet}` | the direction |
| `snmp.interface.oper.status` | `hw.network.up` (gauge, 1 for up) | `1` | `hw.network.oper_state`: `up`, `down`, `testing`, `unknown`, `dormant`, `notPresent`, `lowerLayerDown` for 1 to 7 |
| `snmp.system.uptime` | `system.uptime` | `s` | none; centiseconds times 0.01, and a wrapped value is emitted as read |
| `wifi.radio.utilization.channel`, `.rx`, `.tx` | the same names | `1` | none; percent times 0.01, and a value above 100 gives a ratio above 1 |

Every interface series carries `hw.type` `network`, `hw.id` from the interface index and `hw.name` from the interface name. `snmp.lldp.neighbor`, `wifi.radio.clients`, `wifi.ssid.clients`, `wifi.radio.channel` and `wifi.ap.status` have no rule and pass unchanged.

The old names `snmp.interface.*` and `snmp.system.uptime` stop with these rules: nothing is written under both names and nothing is backfilled. Dashboards and alerts that read the old names change to the new ones.

## Join rules

A join pairs two metrics by an index attribute and combines each pair into one gauge point. Joins run before the rules, so the inputs of a join are not seen by the rules.

```yaml
hwmap:
  joins:
    - name: supply-fill
      first:  {metric: printer.supply.level,    index: supply.index}
      second: {metric: printer.supply.capacity, index: supply.index}
      operation: ratio                  # ratio: first / second; difference: first - second
      target: printer.supply.fill
      unknown_values: [-1, -2, -3]      # either input equal to one of these gives no point
    - name: qnap-usage
      first:  {metric: qnap.volume.size, index: volume.index}
      second: {metric: qnap.volume.free, index: volume.index}
      operation: difference
      target: hw.logical_disk.usage
```

Invented sample: level 50 and capacity 200, both with `supply.index` 1, give `printer.supply.fill` 0.25 with the attributes of the level point. Size 100 and free 40 of volume 1 give `hw.logical_disk.usage` 60.

- Pairing is by the value of the index attribute, within one resource and one batch (the points of one SNMP scrape arrive together). Points in different batches or resources do not pair.
- The output is a gauge with the name `target`, the attributes and timestamps of the first input point, and the resource of the inputs. The unit is `unit`, else `1` for a ratio and the unit of `first` for a difference. A ratio is a double; a difference of two integers is an integer.
- A pair with an input in `unknown_values` gives no point and no count.
- A point with no partner, with no index attribute, or a ratio with a zero divisor gives no point and is counted in `otelcol_hwmap_unjoined_points{metric}`. The metric is the point's own metric, or the divisor metric for a zero divisor.
- Every point of both input metrics is consumed. If an index repeats within one metric, points pair in order and the extra ones are counted.
- Load fails on a missing name, metric, index or target, two inputs with the same metric, an operation other than `ratio` or `difference`, an unknown unit, or a duplicate join name.

## Counters

| Counter | Counts |
|---|---|
| `otelcol_hwmap_unmapped_points{metric}` | Points no rule matched (every point of a metric that has no rule, and points of a metric whose rules all said no). They pass unchanged. |
| `otelcol_hwmap_unmapped_bits{rule}` | Set bits of a `bitmask` value that the rule gives no name. |
| `otelcol_hwmap_unmapped_states{rule}` | Points whose state text is not in the `status.map` of the rule, or not in the `enum_gauge.names` of the rule. |
| `otelcol_hwmap_unjoined_points{metric}` | Join input points with no partner, no index attribute, or a zero divisor. |

## Hosts table

Set `hosts` to the path of a table file to give each host its own sensor names and model. The file is a YAML list read once at start through the common lookup loader. Each row has a `host` glob, an optional `index_names` map and optional `resource` attributes. The invented example below uses a made-up model.

```yaml
processors:
  hwmap:
    hosts: /etc/otelcol/hwmap-hosts.yaml
    rules: [...]
```

```yaml
# hwmap-hosts.yaml (invented example)
- host: "sw-lab-*"
  index_names:
    "10": "Gi1/0/10"
  resource:
    hw.model: EX-SW-48P
```

- The row is the first whose glob matches the resource attribute `host.name`. A host with no match keeps the shape its rules give.
- A rule with `index_names.attribute` reads the index from that attribute. The row's `index_names` entry sets `hw.name` and wins over the rule's `names`; `hw.id` stays the index. An index the row does not list falls back to the rule.
- The row's `resource` attributes are set on the resource of a batch that holds an emitted point, after the rule's own `resource`.
- The load fails on a missing file, a row with no `host`, a repeated glob, a bad glob, a resource with an empty key or a row with a key this table does not have (the error names the file, the row and the key). An empty file and `[]` are tables with no rows.

## Checks at load

The config does not load on a duplicate rule name or match, a missing name, metric or target, a plain unit outside the list (a curly-brace unit passes), a scale that is 0, negative, NaN or infinite, an unbalanced `{` in a template, an empty attribute key, a status map that points to a state not in `states`, a `default_state` not in `states`, an `attribute` source with no attribute, or an `index_names` with no attribute. An `enum_gauge` also fails on an empty `on` list, an `on` entry that is not in `names`, an empty key or entry, and a rule that has more than one of `status`, `enum_gauge`, `bitmask` and `count`. A `bitmask` also fails on no bits, a key that is not an index from 0 to 62, or an empty name; a `count` on a missing attribute. A `bitmask` or `count` rule with an `also` list fails: `also` entries are for `status`, `enum_gauge` and plain value rules. An `also` entry fails on the same faults, and on a missing `target`. The error names the rule and the entry.

## Limits

- A rule maps one metric to one metric, and with `also` entries to several outputs of the same point. A value computed from two metrics needs a join rule (see above); a join pairs points of one resource and one batch only.
- The rules of one metric are tried in order for each point, so keep them to tens. A metric with 10,000 rules costs about 1.3 ms for each point no rule matches; 10,000 rules over different metrics load in tens of milliseconds and cost nothing per point.
- A point that matches a rule whose state text is not in the map, with no default state, passes unchanged and is counted in `otelcol_hwmap_unmapped_states`, not in `otelcol_hwmap_unmapped_points`, because a rule did match it.
- Histograms and summaries pass unchanged and are counted.
- Texts taken from a point (state text, rendered labels) are made valid UTF-8 and cut at 256 bytes.

## Sample

`test/configs/scrape-hwmap.yaml` holds rules for temperatures with thresholds, a state enum, sensors named by index, a text state with a default, unit conversions, and the interface, uptime and Wi-Fi rules. The unit tests of the processor load that file.
