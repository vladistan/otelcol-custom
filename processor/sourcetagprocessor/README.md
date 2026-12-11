# sourcetag processor

Sets `log.source`, `event.category` and cloud resource attributes on cloud log records, and tags filelog records from a path table. See `docs/scrape-collector.md` for the provider rules and metrics.

## Config

| Option | Default | Meaning |
|---|---|---|
| `provider` | empty | `aws`, `gcp` or `azure`. It may be empty only when `file_paths` has rows; then only the path table runs. |
| `file_paths` | empty | List of path rows. When empty, no file rule runs. |
| `file_paths[].contains` | empty | Substring of `log.file.path`. Required in every row. |
| `file_paths[].service_name` | empty | Resource `service.name` of a matching record. |
| `file_paths[].log_source` | empty | `log.source` of a matching record. A row sets this, `service_name` or both. |
| `file_fallback` | `true` | With `true`, every file record gets `log.source` `file` when no row sets one. With `false`, only a record whose path matches a row gets `log.source` and `log_type`; any other file record is left as it is. |

A provider and one path row (the names are invented):

```yaml
processors:
  sourcetag/aws:
    provider: aws
    file_paths:
      - contains: ExampleDB
        service_name: example-db
        log_source: example.file
```

## File paths

A record with a `log.file.name` or `log.file.path` attribute (set by the filelog receiver with `include_file_name` and `include_file_path`) is a file record. With `file_paths` set, every file record gets:

- `log.source=file`, or the `log_source` of the last matching row that sets one
- `log_type`: the first of `access`, `error`, `debug` or `info` found in the file name, in either case, with the case of the file name kept. A name with none of them gets no `log_type`.
- `service.name` on the resource, from the rows

A row is `contains` plus `service_name`, `log_source` or both. A row matches when `log.file.path` contains the substring. Rows are tried in order and the last matching row that sets a value wins for that value. A path that matches no row gets no `service.name`. Records of one resource that resolve to different services move into separate resources, as the filelog receiver groups them. A `log.source` or `log_type` the record already holds is kept. With `file_fallback: false`, a record whose path matches no row gets neither tag. A record with no file attribute is not touched.

```yaml
processors:
  sourcetag/files:
    file_paths:
      - contains: ExampleDB
        service_name: example-db
      - contains: /app/logs/
        service_name: example-db
      - contains: /pipeline/
        service_name: example-pipeline
      - contains: /var/log/hv
        service_name: example-hypervisor
```

The names above are invented. An empty `contains`, or a row with neither `service_name` nor `log_source`, fails the start. The macOS edge collector uses a row with only `log_source: macos.diag` for the crash report folders.

## Migration from OTTL

The filelog operators this replaces, in order, with generic names:

```yaml
filelog/custom:
  include: [/srv/ExampleDB/Logs/*.txt]
  include_file_name: true
  include_file_path: true
  operators:
    - type: add
      field: attributes["log.source"]
      value: file
    - type: regex_parser
      parse_from: attributes["log.file.name"]
      regex: '(?i)(?P<log_type>access|error|debug|info)'
      on_error: send
    - type: add
      field: resource["service.name"]
      value: example-db
      if: attributes["log.file.path"] != nil and attributes["log.file.path"] contains "ExampleDB"
```

Remove the operators and add one `file_paths` row per `add` of `service.name`. Run `sourcetag` after the filelog receiver. A test in this package compares the processor with a Go version of these operators.
