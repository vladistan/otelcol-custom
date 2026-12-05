-- Undoes 002 and the Pod object feed. The order matters: stop the feed, put
-- back the range view that does not read ended_at, then drop the column.
DROP VIEW IF EXISTS flowlogs.endpoint_seen_from_pod_objects ON CLUSTER default;

-- Ownership ranges the dictionary loads: one row per address and owner with
-- a start and an end. An end of NULL means the owner is still active.
--  1. merged:  one row per address and workload from the partial rows.
--  2. valid_from is the pod start time when known, else the first sighting.
--  3. shared:  an address with two workloads seen at the same time belongs
--              to a node (host-network pods). It keeps one row per node,
--              with the node name only.
--  4. valid_to: the next owner's start, or ten minutes after the last
--              sighting when nobody follows, or NULL while the owner is active.
--  5. Ranges that ended more than 12 hours ago are dropped.
CREATE OR REPLACE VIEW flowlogs.endpoint_range_v ON CLUSTER default
DEFINER = CURRENT_USER SQL SECURITY DEFINER AS
WITH
merged AS (
    SELECT
        cloud, addr, uid, src,
        min(started_at) AS started_at,
        min(first_seen) AS first_seen,
        max(last_seen) AS last_seen,
        any(cluster) AS cluster, any(namespace) AS namespace, any(pod) AS pod,
        any(workload) AS workload, any(service) AS service, any(instance) AS instance
    FROM flowlogs.endpoint_seen
    GROUP BY cloud, addr, uid, src
),
spans AS (
    SELECT *, least(coalesce(started_at, first_seen), first_seen) AS valid_from
    FROM merged
),
overlap AS (
    SELECT *,
        max(last_seen) OVER (PARTITION BY cloud, addr ORDER BY first_seen, uid
                             ROWS BETWEEN UNBOUNDED PRECEDING AND 1 PRECEDING) AS prev_last_seen
    FROM spans
),
marked AS (
    SELECT *, max(first_seen < prev_last_seen) OVER (PARTITION BY cloud, addr) AS shared
    FROM overlap
),
owners AS (
    SELECT cloud, addr, valid_from, last_seen, cluster, namespace, pod, workload, service, instance
    FROM marked
    WHERE NOT shared
    UNION ALL
    SELECT cloud, addr, min(valid_from), max(last_seen), any(cluster), '', '', '', '', instance
    FROM marked
    WHERE shared
    GROUP BY cloud, addr, instance
),
chained AS (
    SELECT *,
        leadInFrame(valid_from, 1, toDateTime(0)) OVER (PARTITION BY cloud, addr
            ORDER BY valid_from, instance, pod ROWS BETWEEN CURRENT ROW AND 1 FOLLOWING) AS next_from
    FROM owners
)
SELECT
    cloud, addr, valid_from,
    multiIf(
        next_from > toDateTime(0), least(last_seen + INTERVAL 10 MINUTE, next_from),
        last_seen < now() - INTERVAL 10 MINUTE, last_seen + INTERVAL 10 MINUTE,
        NULL) AS valid_to,
    cluster, namespace, pod, workload, service, instance
FROM chained
WHERE coalesce(valid_to, now()) >= now() - INTERVAL 12 HOUR;

ALTER TABLE flowlogs.endpoint_seen ON CLUSTER default DROP COLUMN IF EXISTS ended_at;
