-- Alert queries for the Windows edge collector. ClickHouse SQL against the otel database.
-- Each query returns rows only when its alert condition holds. Run every 5 minutes.

-- 1. A Windows service stopped or crashed in the last 15 minutes.
-- 7036 with state "stopped" is a clean stop, 7034 and 7031 are crashes.
-- Add AND service IN (...) to watch named services only; routine stops are common.
SELECT
    Timestamp,
    HostName,
    LogAttributes['winlog.event_data.param1'] AS service,
    if(LogAttributes['winlog.event_id'] = '7036', 'stopped', 'crashed') AS state
FROM otel.otel_logs
WHERE Timestamp > now() - INTERVAL 15 MINUTE
  AND LogAttributes['winlog.provider_name'] = 'Service Control Manager'
  AND (
        (LogAttributes['winlog.event_id'] = '7036'
         AND LogAttributes['winlog.event_data.param2'] = 'stopped')
        OR LogAttributes['winlog.event_id'] IN ('7034', '7031')
      )
ORDER BY Timestamp DESC;

-- 2. A Windows host sent no metric for more than 2 send windows (120 s).
-- This also catches a stopped otelcol-edge service and a gateway outage.
-- The 1 day look-back drops hosts that were retired.
SELECT
    HostName,
    max(TimeUnix) AS last_seen,
    dateDiff('second', max(TimeUnix), now()) AS silent_seconds
FROM otel.otel_metrics_gauge
WHERE ResourceAttributes['os.type'] = 'windows'
  AND TimeUnix > now() - INTERVAL 1 DAY
GROUP BY HostName
HAVING silent_seconds > 120;

-- 3. Dropped-event spike: the last 15 minutes against the average of the 6 hours before.
-- Needs the collector's own counters in ClickHouse. Fires above 100 events and 3 times the average.
-- A counter reset after a restart reads as zero growth.
SELECT
    HostName,
    Attributes['rule'] AS rule,
    greatest(maxIf(Value, TimeUnix >= now() - INTERVAL 15 MINUTE)
           - minIf(Value, TimeUnix >= now() - INTERVAL 15 MINUTE), 0) AS recent,
    greatest(maxIf(Value, TimeUnix < now() - INTERVAL 15 MINUTE)
           - minIf(Value, TimeUnix < now() - INTERVAL 15 MINUTE), 0) / 24 AS average_15m
FROM otel.otel_metrics_sum
WHERE MetricName = 'otelcol_winlog_events_dropped'
  AND TimeUnix > now() - INTERVAL 375 MINUTE
GROUP BY HostName, rule
HAVING recent > 100 AND recent > 3 * average_15m;

-- 3b. Collected-event spike per host, from the log rows. Use it while query 3 has no data.
-- Counts events that survived the drop rules, so it shows a rule that stopped matching.
SELECT
    HostName,
    countIf(Timestamp >= now() - INTERVAL 15 MINUTE) AS recent,
    countIf(Timestamp < now() - INTERVAL 15 MINUTE) / 24 AS average_15m
FROM otel.otel_logs
WHERE Timestamp > now() - INTERVAL 375 MINUTE
  AND LogAttributes['log.source'] LIKE 'winlog:%'
GROUP BY HostName
HAVING recent > 500 AND recent > 3 * average_15m;
