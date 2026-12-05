-- Stand-ins for the tables the dictionary reads and fills: the log table
-- with the three columns the feeds use, and a flow table with the columns the
-- lookup and the 12 name columns need.
CREATE DATABASE IF NOT EXISTS flowlogs;
CREATE TABLE IF NOT EXISTS default.otel_logs
(
    Timestamp          DateTime64(9),
    ResourceAttributes Map(LowCardinality(String), String),
    LogAttributes      Map(LowCardinality(String), String)
)
ENGINE = MergeTree ORDER BY Timestamp;
CREATE TABLE IF NOT EXISTS flowlogs.flow_log
(
    label             String,
    cloud             LowCardinality(String),
    srcaddr           String,
    dstaddr           String,
    start_time        DateTime,
    src_k8s_cluster   String,
    src_k8s_namespace String,
    src_k8s_pod       String,
    src_k8s_workload  String,
    dst_k8s_cluster   String,
    dst_k8s_namespace String,
    dst_k8s_pod       String,
    dst_k8s_workload  String,
    src_service       String,
    dst_service       String,
    src_instance      String,
    dst_instance      String
)
ENGINE = MergeTree ORDER BY start_time;
