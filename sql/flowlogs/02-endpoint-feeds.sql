-- Feed 1, pods: the container logs carry the pod address and identity as
-- resource attributes. The log table is default.otel_logs.
-- A cloud other than aws and gcp is written as onprem, like flow_log.cloud.
CREATE MATERIALIZED VIEW IF NOT EXISTS flowlogs.endpoint_seen_from_pods ON CLUSTER default
TO flowlogs.endpoint_seen AS
SELECT
    multiIf(ResourceAttributes['cloud.provider'] = 'aws', 'aws',
            ResourceAttributes['cloud.provider'] = 'gcp', 'gcp', 'onprem') AS cloud,
    ResourceAttributes['k8s.pod.ip'] AS addr,
    ResourceAttributes['k8s.pod.uid'] AS uid,
    'k8s_pod' AS src,
    ResourceAttributes['k8s.cluster.name'] AS cluster,
    ResourceAttributes['k8s.namespace.name'] AS namespace,
    ResourceAttributes['k8s.pod.name'] AS pod,
    coalesce(nullIf(ResourceAttributes['k8s.deployment.name'], ''),
             nullIf(ResourceAttributes['k8s.statefulset.name'], ''),
             nullIf(ResourceAttributes['k8s.daemonset.name'], ''),
             nullIf(ResourceAttributes['k8s.cronjob.name'], ''), '') AS workload,
    ResourceAttributes['service.name'] AS service,
    ResourceAttributes['k8s.node.name'] AS instance,
    nullIf(parseDateTimeBestEffortOrZero(ResourceAttributes['k8s.pod.start_time']), toDateTime(0)) AS started_at,
    toDateTime(min(Timestamp)) AS first_seen,
    toDateTime(max(Timestamp)) AS last_seen
FROM default.otel_logs
WHERE ResourceAttributes['k8s.pod.ip'] != '' AND ResourceAttributes['k8s.pod.uid'] != ''
GROUP BY cloud, addr, uid, cluster, namespace, pod, workload, service, instance, started_at;

-- Feed 2, hosts: the edge collectors report the host addresses as a JSON
-- array in host.ip. Loopback, link-local and empty values are left out.
CREATE MATERIALIZED VIEW IF NOT EXISTS flowlogs.endpoint_seen_from_hosts ON CLUSTER default
TO flowlogs.endpoint_seen AS
SELECT
    multiIf(ResourceAttributes['cloud.provider'] = 'aws', 'aws',
            ResourceAttributes['cloud.provider'] = 'gcp', 'gcp', 'onprem') AS cloud,
    addr,
    ResourceAttributes['host.id'] AS uid,
    'host' AS src,
    '' AS cluster,
    '' AS namespace,
    '' AS pod,
    '' AS workload,
    '' AS service,
    ResourceAttributes['host.name'] AS instance,
    CAST(NULL, 'Nullable(DateTime)') AS started_at,
    toDateTime(min(Timestamp)) AS first_seen,
    toDateTime(max(Timestamp)) AS last_seen
FROM default.otel_logs
ARRAY JOIN if(startsWith(ResourceAttributes['host.ip'], '['),
              JSONExtract(ResourceAttributes['host.ip'], 'Array(String)'),
              [ResourceAttributes['host.ip']]) AS addr
WHERE ResourceAttributes['host.id'] != '' AND ResourceAttributes['k8s.pod.uid'] = ''
  AND addr != '' AND addr != '::1'
  AND NOT startsWith(addr, '127.') AND NOT startsWith(addr, '169.254.') AND NOT startsWith(lower(addr), 'fe80:')
GROUP BY cloud, addr, uid, instance;

-- Extension point: a feed for network interfaces writes the same columns
-- with src = 'eni'. The view and the dictionary need no change.
