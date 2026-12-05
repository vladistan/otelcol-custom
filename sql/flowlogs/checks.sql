-- Checks for the owners of the dictionary. Each query is read-only.

-- 1. Before the migration and after every restart: the dictionary has loaded.
-- status must be LOADED and last_exception empty. A dictionary that never
-- loaded makes an INSERT into flow_log fail.
SELECT name, status, element_count, last_successful_update_time, last_exception
FROM system.dictionaries
WHERE database = 'flowlogs' AND name = 'endpoint_dict';

-- 2. How many ranges the dictionary holds, by feed.
SELECT src, count() AS ranges FROM flowlogs.endpoint_seen GROUP BY src;

-- 3. Flows of the last hour that no range named (either side).
SELECT
    cloud,
    count() AS flows,
    countIf(src_instance = '' AND src_k8s_pod = '') AS src_unnamed,
    countIf(dst_instance = '' AND dst_k8s_pod = '') AS dst_unnamed
FROM flowlogs.flow_log
WHERE start_time > now() - INTERVAL 1 HOUR
GROUP BY cloud
ORDER BY cloud;

-- 4. Look up one address at one time.
SELECT dictGetOrDefault('flowlogs.endpoint_dict', 'pod', ('aws', '192.0.2.10'), now() - INTERVAL 1 HOUR, '') AS pod;
