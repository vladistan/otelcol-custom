-- Adds the end time a Pod object reports to a table created without it.
-- Run it before 05-endpoint-feed-pod-objects.sql, then run 03 again so the
-- range view reads the column. It is safe to run twice.
ALTER TABLE flowlogs.endpoint_seen ON CLUSTER default
    ADD COLUMN IF NOT EXISTS ended_at SimpleAggregateFunction(min, Nullable(DateTime)) AFTER started_at;
