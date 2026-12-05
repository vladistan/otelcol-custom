# Flow enrichment by address and time

Flow rows carry addresses. Twelve columns of `flowlogs.flow_log` hold the names of the workloads behind them: cluster, namespace, pod and workload for each side, and service and instance for each side. A ClickHouse dictionary of time ranges fills those columns when a row is inserted. The lookup uses the flow **start time**, not the arrival time, so a flow that arrives hours late still gets the name of the workload that held the address when the flow began.

The SQL is in `sql/flowlogs/`. The database owners copy it to the cluster. This repository holds the SQL, this page and the test.

## Columns

| Column | Dictionary attribute | Meaning |
|---|---|---|
| `src_k8s_cluster`, `dst_k8s_cluster` | `cluster` | cluster name of the pod |
| `src_k8s_namespace`, `dst_k8s_namespace` | `namespace` | namespace of the pod |
| `src_k8s_pod`, `dst_k8s_pod` | `pod` | pod name |
| `src_k8s_workload`, `dst_k8s_workload` | `workload` | deployment, stateful set, daemon set or cron job of the pod |
| `src_service`, `dst_service` | `service` | the `service.name` of the pod |
| `src_instance`, `dst_instance` | `instance` | the node that runs the pod, or the host name for a host address |

## Objects

| File | Object | Role |
|---|---|---|
| `00-reader-account.sql` | `flow_dict_reader` | account the dictionary reads with: `SELECT` on the range view only |
| `01-endpoint-seen.sql` | `flowlogs.endpoint_seen` | one row per address and workload seen in the last 13 hours |
| `02-endpoint-feeds.sql` | `endpoint_seen_from_pods`, `endpoint_seen_from_hosts` | the two feeds, as materialized views on `default.otel_logs` |
| `03-endpoint-range-view.sql` | `flowlogs.endpoint_range_v` | ownership ranges: address, start, end, names |
| `04-endpoint-dict.sql` | `flowlogs.endpoint_dict` | the dictionary, `COMPLEX_KEY_RANGE_HASHED`, key `(cloud, address)` |
| `05-endpoint-feed-pod-objects.sql` | `endpoint_seen_from_pod_objects` | the Pod object feed, a materialized view on `default.otel_logs` |
| `migrations/001-flow-log-name-defaults.sql` | column defaults | the 12 columns take the dictionary value at insert |
| `migrations/001-flow-log-name-defaults.rollback.sql` | | plain `''` defaults again |
| `migrations/002-endpoint-seen-ended-at.sql` | column `ended_at` | end time a Pod object reports |
| `migrations/002-endpoint-seen-ended-at.rollback.sql` | | drops the feed and the column, restores the old view |
| `checks.sql` | | read-only queries for the owners |

The files use `ON CLUSTER default` and a replicated engine. On a single server remove `ON CLUSTER default` and use `AggregatingMergeTree`; the test does exactly that. The feeds read `default.otel_logs`: change the name if the log table lives elsewhere.

## Feeds

- **The pod feed.** Container logs carry the pod address and identity as resource attributes: `k8s.pod.ip`, `k8s.pod.uid`, `k8s.pod.name`, `k8s.pod.start_time`, the namespace, the node, the cluster and the workload names. Each pod gives a start and a last sighting. The cloud is `aws` or `gcp` from `cloud.provider`, and `onprem` otherwise.
- **The host feed.** Edge collectors report `host.ip` (a list), `host.id` and `host.name`. Each address of the list gives a range that names the host. Loopback, link-local and empty values are left out.
- **Pod objects.** The cluster collector already watches Pod objects, and they give the exact start and end of a pod. The cluster collector copies six facts into record attributes (`test/configs/k8s-cluster-pod-objects.yaml`), and `05-endpoint-feed-pod-objects.sql` writes them to `flowlogs.endpoint_seen` with `src = 'k8s_pod_obj'`. See the section Pod objects. The receiver config of the owners of the Kubernetes objects receiver must stop excluding DELETED events, so that the feed gets the end time.
- **AWS network interfaces and instances.** The AWS network interface and instance feed is a 0.3.21 backlog note: it is not part of this release. Its interface rows use the same columns with `src = 'eni'`; the view and the dictionary stay as they are.

## Pod objects

The cluster collector already collects Pods in watch mode, and the receiver excludes DELETED events. The only config change this feed needs is to stop excluding DELETED events. The sample config `test/configs/k8s-cluster-pod-objects.yaml` is a Helm values fragment owned by the infra owners. It is a reference to compare with the deployed block: the `pods` watch, the statements that copy the facts below into record attributes, and the RBAC rule `get, list, watch` on `pods`. It changes no body.

| Attribute | Pod object field | Use |
|---|---|---|
| `k8s.pod.ip` | `status.podIP` | address of the range |
| `k8s.pod.ips` | `status.podIPs` | second address of a dual-stack pod |
| `k8s.pod.start_time` | `status.startTime` | `valid_from` |
| `k8s.pod.node` | `spec.nodeName` | `instance` |
| `k8s.pod.owner.kind`, `k8s.pod.owner.name` | `metadata.ownerReferences[0]` | workload |

Rules:

1. **End of a pod.** The end is the time of the first record that reports the pod deleted, or in phase `Succeeded` or `Failed`. The column `ended_at` of `endpoint_seen` holds it. The range view uses it as `valid_to`, or the start of the next owner when that is earlier.
2. **One range per pod.** The view merges the rows of the container logs and of the Pod objects by cloud, address and pod uid. Names come from whichever feed has them; the service comes from the container logs only.
3. **No row.** A pod without an address (Pending) or without a uid gives no row, and so does a record of another object kind.
4. **Workload.** A ReplicaSet owner gives its Deployment name, a Job owner gives its CronJob name, any other owner gives its own name.
5. **Without DELETED events.** Nothing changes for the pod feed. `ended_at` stays empty, and a range closes ten minutes after the last record.

Install: run `migrations/002-endpoint-seen-ended-at.sql` on an existing table, run `03-endpoint-range-view.sql` again, then `05-endpoint-feed-pod-objects.sql`. Rollback: `migrations/002-endpoint-seen-ended-at.rollback.sql`.

`test/podobjects` runs the statements of the sample config on the Pod object fixtures that the SQL test also reads.

## Rules

1. **Key.** The key is the cloud and the address. The same private address in two clouds is two keys. Two networks of one cloud that reuse an address are not told apart.
2. **Start time.** A lookup passes the flow start time. A range covers the time when `valid_from <= start time <= valid_to`; an end of `NULL` means the workload is still active.
3. **12 hours.** The view keeps ranges that ended at most 12 hours ago, and ranges that are still open. A flow that started before the history stays empty. A pod that has run for 20 hours keeps its open range, so a flow that started 13 hours ago still gets its name.
4. **Closing a range.** The end is the start of the next owner of the address. With no next owner, the end is ten minutes after the last sighting; while the workload is still seen, the range stays open. A quiet pod with traffic can be missed.
5. **Boundary.** When one range ends at the instant the next starts, the next range wins (`range_lookup_strategy 'max'`).
6. **Shared addresses.** Pods on the host network use the address of their node, so several pods are seen on one address at the same time. Such an address gets one range per node, with the node name in `instance` and no pod, workload or service.
7. **No covering range.** A flow with no covering range keeps `''` in all twelve columns. The query in `checks.sql` counts those flows per cloud.
8. **No repair job.** Stored rows are never updated. The default applies to new inserts only. There is no Redis and no snapshot in the collector.

## The insert rule

The default fills a column only when the `INSERT` leaves the column out. Loaders and the flow log exporter must omit the name columns. An `INSERT` that sends `''` explicitly keeps `''`. The exporter names a column when any row of a batch has a value for it, so a component that fills some of the name columns for some rows blocks the default for the other rows of the batch.

### Loader that names the columns

A loader whose source gives names for some rows (the GCP loader) keeps the name from the source and fills an empty one. Use this form for each of the twelve columns, with `'gcp'` as the cloud and the address of the side:

```sql
if(src_k8s_cluster   != '', src_k8s_cluster,   dictGetOrDefault('flowlogs.endpoint_dict', 'cluster',   ('gcp', srcaddr), start_time, ''))
if(src_k8s_namespace != '', src_k8s_namespace, dictGetOrDefault('flowlogs.endpoint_dict', 'namespace', ('gcp', srcaddr), start_time, ''))
if(src_k8s_pod       != '', src_k8s_pod,       dictGetOrDefault('flowlogs.endpoint_dict', 'pod',       ('gcp', srcaddr), start_time, ''))
if(src_k8s_workload  != '', src_k8s_workload,  dictGetOrDefault('flowlogs.endpoint_dict', 'workload',  ('gcp', srcaddr), start_time, ''))
if(src_service       != '', src_service,       dictGetOrDefault('flowlogs.endpoint_dict', 'service',   ('gcp', srcaddr), start_time, ''))
if(src_instance      != '', src_instance,      dictGetOrDefault('flowlogs.endpoint_dict', 'instance',  ('gcp', srcaddr), start_time, ''))
```

The `dst_` columns use the same form with `dstaddr`: `dst_k8s_cluster`, `dst_k8s_namespace`, `dst_k8s_pod`, `dst_k8s_workload`, `dst_service` and `dst_instance`.

## Install

1. Run `00-reader-account.sql` to `04-endpoint-dict.sql` in order. The dictionary reads with the reader account `flow_dict_reader`, so the account must exist before `04`. It has `SELECT` on the range view only. It has no password and accepts local connections only: the owners replace that with a managed credential. The view is `SQL SECURITY DEFINER` (ClickHouse 24.2 or later): it reads `endpoint_seen` with the rights of the account that runs `03`, so that account needs `SELECT` on the table and must not be dropped.
2. The dictionary must load eagerly: set `dictionaries_lazy_load = 0` on the server. It then loads at every start, as well as when it is created.
3. Check that the dictionary is loaded (`checks.sql`, query 1).
4. Run `migrations/001-flow-log-name-defaults.sql`.
5. Change the GCP loader to the form above.

To undo, run the rollback file. Rows stored with names keep them.

## Failure mode

A dictionary that has never loaded makes every `INSERT` into `flow_log` fail with code 107. The exporter retries and then drops the batch as `insert_failed`. Run query 1 of `checks.sql` before the migration and after every restart, and alert on a non-empty `last_exception`. A reload that fails after a good load keeps the old data.

The dictionary reloads every 30 to 90 seconds. A pod younger than that lag, when the flow row is inserted, stays unnamed.

## Test

`test/scrape/flowdict_test.go` starts a throwaway ClickHouse server from the local `clickhouse` binary and skips when the binary is missing. It runs the SQL files, loads logs of synthetic pods and hosts, and compares two golden files in `test/scrape/testdata/flowdict/`: the ranges the view produces (`ranges.tsv`, times in seconds from the test start) and the enriched flow rows (`enriched.tsv`). The cases are address reuse inside the history, the boundary instant, a flow before the history, a range older than 12 hours, an open range, the same address in another cloud, a shared node address, a host address, a loader that names a column, and an explicit empty string. A second test reloads the dictionary after new logs and runs the rollback. Run it with:

```
cd test/scrape && go test -run TestFlowDict ./...
```

Add `-update-flowdict` to rewrite the golden files after a deliberate change.
