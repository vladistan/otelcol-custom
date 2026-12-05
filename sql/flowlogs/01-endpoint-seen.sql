-- Addresses seen with a workload during the last 13 hours, one row per
-- address and workload. The feeds in 02 write it; the view in 03 reads it.
-- Names are stable per workload; the range view keeps the non-empty one.
-- started_at is NULL for a feed that knows no start time. ended_at is the
-- earliest time a feed saw the owner end (a deleted or finished Pod object),
-- and NULL while no feed reports an end.
CREATE TABLE IF NOT EXISTS flowlogs.endpoint_seen ON CLUSTER default
(
    cloud      LowCardinality(String),
    addr       String,
    uid        String,
    src        LowCardinality(String),
    cluster    SimpleAggregateFunction(any, String),
    namespace  SimpleAggregateFunction(any, String),
    pod        SimpleAggregateFunction(any, String),
    workload   SimpleAggregateFunction(any, String),
    service    SimpleAggregateFunction(any, String),
    instance   SimpleAggregateFunction(any, String),
    started_at SimpleAggregateFunction(min, Nullable(DateTime)),
    ended_at   SimpleAggregateFunction(min, Nullable(DateTime)),
    first_seen SimpleAggregateFunction(min, DateTime),
    last_seen  SimpleAggregateFunction(max, DateTime)
)
ENGINE = ReplicatedAggregatingMergeTree
ORDER BY (cloud, addr, uid, src)
TTL last_seen + INTERVAL 13 HOUR;
