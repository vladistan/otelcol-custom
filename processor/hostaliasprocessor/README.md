# hostalias processor

Sets the resource attributes `host.display_name` and, where the row gives one, `host.class` on metrics from a table keyed on `host.name`. Logs and traces pass through unchanged.

## Configuration

| Option | Default | Meaning |
|--------|---------|---------|
| `table` | none, required | Path of the table file |

```yaml
processors:
  hostalias:
    table: /etc/otelcol/host-aliases.yaml
```

## Table file

A YAML list of rows. Each row has `host` (the `host.name` value) and may have `display_name` (may contain spaces) and `host.class`. A row may give `host.class` without `display_name`; it then writes only `host.class` and leaves `host.display_name` as it is.

```yaml
- host: node-a.example.net
  display_name: Alpha Node
  host.class: storage
- host: node-c
  display_name: Charlie Storage Box
```

## Behavior

- A resource whose `host.name` equals a `host` exactly (case-sensitive) gets `host.display_name` when the row has a `display_name`. An existing value is overwritten.
- A matched row with a non-empty `host.class` also sets `host.class` and overwrites an existing value. Without that key `host.class` is unchanged. A table with no `host.class` key is valid.
- A resource with no row, or with no `host.name`, is unchanged.
- An empty file and `[]` are valid tables and change nothing.
- A missing file, a row with an empty `host`, a repeated `host` or a row with an unknown key fails config validation. The error names the path, the row and, for an unknown key, the key.
- The file is read once at start.

## Migration from OTTL

The processor replaces a transform like this one:

```yaml
transform/hostalias:
  metric_statements:
    - context: resource
      statements:
        - set(attributes["host.display_name"], "Alpha Node") where attributes["host.name"] == "node-a.example.net"
        - set(attributes["host.display_name"], "Charlie Storage Box") where attributes["host.name"] == "node-c"
```

Each statement becomes one row of the table. Replace `transform/hostalias` in the metrics pipelines with `hostalias`.
