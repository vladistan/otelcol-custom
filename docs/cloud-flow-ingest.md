# Cloud flow ingest

The gateway reads AWS and GCP VPC flow log files from S3 and writes them as rows of the flow table with a second `flowlog` exporter instance. Column mapping, name columns and redelivery are in `docs/flowlog.md`. This page lists the components, the options each needs and the checks to run before the old loaders stop.

## Path of one file

1. S3 sends an object-created event to an SQS queue.
2. The `aws_s3` receiver reads the message, downloads the object and calls the encoding extension for its suffix.
3. The extension decodes the file into log records. One file is one batch.
4. The receiver adds `aws.s3.bucket`, `aws.s3.key` and `aws.s3.last_modified` to each resource.
5. The `flowlog` exporter writes the batch with one insert for each set of name columns.
6. The receiver deletes the SQS message only when the exporter returned no error.

A failed insert keeps the message in the queue. The file is read again after the visibility timeout, and the deduplication token stops a second copy.

## Components

| Component | Option | Effect |
|---|---|---|
| `aws_s3` receiver (`receiver/awss3receiver`) | `object_attributes: true` | Adds bucket, key as stored and object time to every resource of a log file. |
| `aws_logs_encoding` (`vpcflow` format) | `vpcflow.raw_fields: true` | Keeps the four address fields and the protocol number as separate attributes. NODATA and SKIPDATA rows keep their interface and time. |
| `google_cloud_logentry_encoding` | `vpcflow_extra_fields: true` | Adds the protocol number and the GKE details of each side. |
| `flowlog` exporter | no `routers`; `sending_queue.enabled: false`; `retry_on_failure.enabled: true` | The resource attribute `cloud.provider` selects the cloud mapping. |

Each option is off by default. With the option off, the component gives the upstream output.

The receiver keeps the key as stored in the bucket, after the URL decoding of the SQS message. A `.gz` suffix stays in `aws.s3.key`. The object time is RFC 3339 in UTC. Without a time from S3, the attribute is left out. The attributes are added to logs only.

## Reference config

`test/configs/gateway-flowlog-cloud.yaml` holds the pipeline `logs/flowlog-cloud`: the receivers `aws_s3/vpcflow` (AWS) and `aws_s3/gcpflow` (GCP), the `memory_limiter` processor and the `flowlog/cloud` exporter, with two encoding extensions. The infra owners replace the bucket, queue and account placeholders. Keep two rules in the deployed config:

- The only processor is `memory_limiter`. A batch processor would join files, and the deduplication token covers one file. When `memory_limiter` refuses a file, the SQS message stays in the queue.
- The exporter has no sending queue. A queue would acknowledge the file before the insert.

The build needs the receiver and both extensions from this repository, not the upstream modules. `builder-gateway.yaml` lists them and replaces them with these directories.

## Parity week

The sample writes to `flowlogs.flow_log_parity`, a table with the DDL of `flow_log`. The exporter sets `loader` to `flowlog-cloud`, so its rows are separate from the rows of the old loaders.

1. Run both paths for seven days.
2. Each day run the checks in `sql/flowlogs/checks-cloud-ingest.sql` for the previous day. Pass `from` and `to` as `--param_from` and `--param_to`.
3. Every check must return no rows, or each row must have a known cause.
4. Change the exporter `table` to `flow_log` and stop the old loaders.

| Check | Rows mean |
|---|---|
| `files_missing_in_parity` | A file is in `flow_log` and not in the parity table. Look in the SQS dead-letter queue. |
| `files_only_in_parity` | A file is in the parity table only. The old loaders skipped it. |
| `row_count_differs` | A file has a different number of rows with addresses. |
| `totals_differ` | A file has different sums of bytes or packets. |
| `wrong_loader` | A row in the parity table has a loader other than `flowlog-cloud`. |

The checks leave out address-less rows. The exporter writes one per NODATA or SKIPDATA record, and the old loaders write none.

## Deduplication on the table

The exporter sets `insert_deduplication_token` for each insert. ClickHouse uses the token only when the table keeps a deduplication window. On a table that is not replicated, set `non_replicated_deduplication_window` on the parity table and on `flow_log`. Without it, a file read twice writes twice. Test this once on the real table: insert one file twice and count the rows.

## Needs

- The gateway image is built from `builder-gateway.yaml`, which includes the patched receiver and both extensions.
- The parity table exists with the DDL of `flow_log` and a deduplication window.
- The writer account has `INSERT` on the parity table.
- Each collector has S3 read and SQS receive and delete permission on its bucket and queue.
- Set a dead-letter queue with a redrive limit on each queue. A file that cannot decode then stops blocking the queue.
