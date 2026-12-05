-- Feed 3, Pod objects: the cluster collectors watch Pod objects and copy the
-- facts below into record attributes (sample: test/configs/k8s-cluster-pod-objects.yaml).
-- The view reads the records of the pods resource and gives each pod address
-- its exact start and end:
--   start: status.startTime of the pod, in k8s.pod.start_time.
--   end:   the first time the watch reported the pod deleted, or in phase
--          Succeeded or Failed. The end is the time of that record.
--   address: k8s.pod.ip and every address in the JSON list k8s.pod.ips.
-- A pod with no address, or with no uid, gives no row. A record of another
-- object kind gives no row. The row has the source k8s_pod_obj; the range view
-- merges it with the rows of feed 1 by pod uid, so the names of the container
-- logs (service) and the exact times of the Pod objects end up in one range.
-- The workload is the owner: a ReplicaSet gives its Deployment, a Job gives
-- its CronJob, any other owner gives its own name.
CREATE MATERIALIZED VIEW IF NOT EXISTS flowlogs.endpoint_seen_from_pod_objects ON CLUSTER default
TO flowlogs.endpoint_seen AS
SELECT
    multiIf(ResourceAttributes['cloud.provider'] = 'aws', 'aws',
            ResourceAttributes['cloud.provider'] = 'gcp', 'gcp', 'onprem') AS cloud,
    addr,
    LogAttributes['k8s.pod.uid'] AS uid,
    'k8s_pod_obj' AS src,
    ResourceAttributes['k8s.cluster.name'] AS cluster,
    coalesce(nullIf(ResourceAttributes['k8s.namespace.name'], ''), nullIf(LogAttributes['k8s.namespace'], ''), '') AS namespace,
    coalesce(nullIf(ResourceAttributes['k8s.pod.name'], ''), nullIf(LogAttributes['k8s.name'], ''), '') AS pod,
    multiIf(LogAttributes['k8s.pod.owner.kind'] = 'ReplicaSet',
                replaceRegexpOne(LogAttributes['k8s.pod.owner.name'], '-[a-z0-9]{5,10}$', ''),
            LogAttributes['k8s.pod.owner.kind'] = 'Job',
                replaceRegexpOne(LogAttributes['k8s.pod.owner.name'], '-[0-9]+$', ''),
            LogAttributes['k8s.pod.owner.name']) AS workload,
    '' AS service,
    coalesce(nullIf(ResourceAttributes['k8s.node.name'], ''), nullIf(LogAttributes['k8s.pod.node'], ''), '') AS instance,
    nullIf(parseDateTimeBestEffortOrZero(LogAttributes['k8s.pod.start_time']), toDateTime(0)) AS started_at,
    min(multiIf(LogAttributes['k8s.object.action'] = 'DELETED' OR LogAttributes['k8s.pod.phase'] IN ('Succeeded', 'Failed'),
                toDateTime(Timestamp), NULL)) AS ended_at,
    toDateTime(min(Timestamp)) AS first_seen,
    toDateTime(max(Timestamp)) AS last_seen
FROM default.otel_logs
ARRAY JOIN arrayDistinct(arrayFilter(a -> a != '', arrayConcat(
    [LogAttributes['k8s.pod.ip']],
    arrayMap(x -> x.1, JSONExtract(LogAttributes['k8s.pod.ips'], 'Array(Tuple(ip String))'))))) AS addr
WHERE LogAttributes['k8s.resource.name'] = 'pods' AND LogAttributes['k8s.pod.uid'] != ''
GROUP BY cloud, addr, uid, cluster, namespace, pod, workload, instance, started_at;
