-- Parity checks for the cloud flow ingest. Each check returns no rows when the table written by the
-- flowlog/cloud exporter (flow_log_parity) agrees with the table the old loaders fill (flow_log).
-- Run each check with the window as parameters, for example:
--   clickhouse-client --param_from='2026-01-01 00:00:00' --param_to='2026-01-02 00:00:00' --multiquery < check.sql
-- A file belongs to the window by received_at, the object time. The cloud exporter also writes one
-- address-less row per NODATA or SKIPDATA record; the checks leave those rows out.

-- check: files_missing_in_parity
SELECT source_file, count() AS rows_in_flow_log
FROM flowlogs.flow_log
WHERE cloud IN ('aws', 'gcp') AND srcaddr != ''
  AND received_at >= {from:DateTime} AND received_at < {to:DateTime}
  AND source_file NOT IN (
    SELECT source_file FROM flowlogs.flow_log_parity
    WHERE received_at >= {from:DateTime} AND received_at < {to:DateTime})
GROUP BY source_file
ORDER BY source_file;

-- check: files_only_in_parity
SELECT source_file, count() AS rows_in_parity
FROM flowlogs.flow_log_parity
WHERE cloud IN ('aws', 'gcp') AND srcaddr != ''
  AND received_at >= {from:DateTime} AND received_at < {to:DateTime}
  AND source_file NOT IN (
    SELECT source_file FROM flowlogs.flow_log
    WHERE received_at >= {from:DateTime} AND received_at < {to:DateTime})
GROUP BY source_file
ORDER BY source_file;

-- check: row_count_differs
SELECT source_file, old.n AS rows_in_flow_log, new.n AS rows_in_parity
FROM (
  SELECT source_file, count() AS n FROM flowlogs.flow_log
  WHERE cloud IN ('aws', 'gcp') AND srcaddr != ''
    AND received_at >= {from:DateTime} AND received_at < {to:DateTime}
  GROUP BY source_file) AS old
INNER JOIN (
  SELECT source_file, count() AS n FROM flowlogs.flow_log_parity
  WHERE cloud IN ('aws', 'gcp') AND srcaddr != ''
    AND received_at >= {from:DateTime} AND received_at < {to:DateTime}
  GROUP BY source_file) AS new USING (source_file)
WHERE old.n != new.n
ORDER BY source_file;

-- check: totals_differ
SELECT source_file, old.b AS bytes_in_flow_log, new.b AS bytes_in_parity,
       old.p AS packets_in_flow_log, new.p AS packets_in_parity
FROM (
  SELECT source_file, sum(bytes) AS b, sum(packets) AS p FROM flowlogs.flow_log
  WHERE cloud IN ('aws', 'gcp') AND srcaddr != ''
    AND received_at >= {from:DateTime} AND received_at < {to:DateTime}
  GROUP BY source_file) AS old
INNER JOIN (
  SELECT source_file, sum(bytes) AS b, sum(packets) AS p FROM flowlogs.flow_log_parity
  WHERE cloud IN ('aws', 'gcp') AND srcaddr != ''
    AND received_at >= {from:DateTime} AND received_at < {to:DateTime}
  GROUP BY source_file) AS new USING (source_file)
WHERE old.b != new.b OR old.p != new.p
ORDER BY source_file;

-- check: wrong_loader
-- The parity table holds only rows of the cloud exporter, loader flowlog-cloud.
SELECT loader, count() AS rows
FROM flowlogs.flow_log_parity
WHERE received_at >= {from:DateTime} AND received_at < {to:DateTime}
  AND loader != 'flowlog-cloud'
GROUP BY loader
ORDER BY loader;
