# journald processor

The journald processor maps journal fields of a log record to resource and record attributes. The
options are described in the main README, sections "Journald resource attributes" to "Container
identity".

## Config

| Key | Default | Meaning |
|---|---|---|
| `set_resource` | `true` | Map the host, machine id, process id, command and unit fields to resource attributes. |
| `map_severity` | `true` | Map `PRIORITY` to the severity. |
| `body_from_message` | `true` | Replace a map body with its `MESSAGE` string. |
| `split_resources` | `true` | Give records with different resource values their own resource. Needs `set_resource`. |
| `keep_fields` | `true` | Keep the unmapped fields in `journald.fields`. |
| `map_extended` | `false` | Map more fields to resource and record attributes. Needs `set_resource`. |
| `skip_when_resource_has` | empty | Resource attributes that stop the journal from setting the process, service and container ones. Needs `set_resource`. |
| `drop_unmapped_underscore` | `false` | Remove the `_` keys of a map body with no `MESSAGE`. |
| `container_identity` | `false` | Set the container attributes and `log.source` from the Docker fields. Needs `set_resource`. |

Because `split_resources` is on by default, `set_resource: false` also needs `split_resources: false`.

## The body must stay a map

The processor reads the journal fields from a map body, so the body must still be a map when the record reaches it. A stanza parser inside the `journald` receiver that runs first must not replace the body with a parsed string, for example a container log parser. If it does, `container.id`, `container.name`, `service.name`, `log.source` and the image are lost. Such a parser belongs on the gateway `logshape`, before the edge processor is adopted: a lab canary on a Docker host lost the identity of about 25 rows this way and was rolled back.

## Migration from OTTL

The edge role sets the container identity with operators of the journald receiver, in this order:

```yaml
receivers:
  journald:
    operators:
      - type: array_to_string
        field: body.MESSAGE
      - type: array_to_string
        field: body.CONTAINER_NAME
      - type: array_to_string
        field: body.CONTAINER_ID
      - type: array_to_string
        field: body.IMAGE_NAME
      - type: add
        field: 'attributes["log.source"]'
        value: journald
      - type: add
        field: 'attributes["log.source"]'
        value: docker
        if: body.CONTAINER_NAME != nil
      - type: copy
        from: body.CONTAINER_ID
        to: 'resource["container.id"]'
        if: body.CONTAINER_ID != nil
      - type: copy
        from: body.CONTAINER_NAME
        to: 'resource["container.name"]'
        if: body.CONTAINER_NAME != nil
      - type: copy
        from: body.IMAGE_NAME
        to: 'resource["container.image.name"]'
        if: body.IMAGE_NAME != nil
      - type: copy
        from: body.CONTAINER_NAME
        to: 'resource["service.name"]'
        if: body.CONTAINER_NAME != nil
```

The option `container_identity` does the same work in this processor. Remove these operators and add the
processor right after the receiver:

```yaml
processors:
  journald:
    set_resource: true
    container_identity: true
```

Cut-over effects:

- `container.id` changes from the 12-hex short id to the 64-hex full id on hosts whose journal entries carry both `CONTAINER_ID` and `CONTAINER_ID_FULL`. A host with only the short id keeps it.
- Queries, alerts and dashboards that match the 12-hex id must change to the 64-hex id.
- Logs and `docker_stats` metrics then join by `container.id`, because the docker stats receiver sets `container.id` to the 64-hex id.
- On a container entry the cgroup path moves to `systemd.cgroup`.
- `log.source` of a record without container fields becomes `journald`. With `map_extended`, the transport moves to `journald.transport`.

Differences from the operators are listed in `test/journaldparity`. The option takes CONTAINER_ID_FULL
before CONTAINER_ID, keeps a service name the resource already has, joins every CONTAINER_* array,
and `set_resource` also maps the host, machine id, process id and command of the journal entry.
