-- Ownership ranges the dictionary loads: one row per address and owner with
-- a start and an end. An end of NULL means the owner is still active.
--  1. merged:  one row per address and owner from the partial rows of every
--              feed; a name is the non-empty one any feed wrote.
--  2. valid_from is the pod start time when known, else the first sighting.
--  3. shared:  an address with two workloads seen at the same time belongs
--              to a node (host-network pods). It keeps one row per node,
--              with the node name only.
--  4. valid_to: the time a Pod object reported the owner ended, when every
--              owner of the address ended; else the next owner's start, or
--              ten minutes after the last sighting when nobody follows, or
--              NULL while the owner is active.
--  5. Ranges that ended more than 12 hours ago are dropped.
-- The view reads endpoint_seen as the account that creates it (definer), so
-- that account needs SELECT on the table and must stay.
CREATE OR REPLACE VIEW flowlogs.endpoint_range_v ON CLUSTER default
DEFINER = CURRENT_USER SQL SECURITY DEFINER AS
WITH
merged AS (
    SELECT
        cloud, addr, uid,
        min(started_at) AS started_at,
        min(ended_at) AS ended_at,
        min(first_seen) AS first_seen,
        max(last_seen) AS last_seen,
        maxIf(cluster, cluster != '') AS cluster,
        maxIf(namespace, namespace != '') AS namespace,
        maxIf(pod, pod != '') AS pod,
        maxIf(workload, workload != '') AS workload,
        maxIf(service, service != '') AS service,
        maxIf(instance, instance != '') AS instance
    FROM flowlogs.endpoint_seen
    GROUP BY cloud, addr, uid
),
spans AS (
    SELECT
        cloud, addr, uid, first_seen, cluster, namespace, pod, workload, service, instance,
        least(coalesce(started_at, first_seen), first_seen) AS valid_from,
        ended_at IS NOT NULL AS ended,
        coalesce(ended_at, last_seen) AS last_seen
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
    SELECT cloud, addr, valid_from, last_seen, ended, cluster, namespace, pod, workload, service, instance
    FROM marked
    WHERE NOT shared
    UNION ALL
    SELECT cloud, addr, min(valid_from), max(last_seen), min(ended), maxIf(cluster, cluster != ''), '', '', '', '', instance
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
        ended AND next_from > toDateTime(0), least(last_seen, next_from),
        ended, last_seen,
        next_from > toDateTime(0), least(last_seen + INTERVAL 10 MINUTE, next_from),
        last_seen < now() - INTERVAL 10 MINUTE, last_seen + INTERVAL 10 MINUTE,
        NULL) AS valid_to,
    cluster, namespace, pod, workload, service, instance
FROM chained
WHERE coalesce(valid_to, now()) >= now() - INTERVAL 12 HOUR;
