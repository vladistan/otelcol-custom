-- Fills the 12 name columns of flow_log at insert time from the endpoint
-- dictionary. Only an INSERT that leaves a name column out gets a value; the
-- rows already stored stay as they are. The lookup uses the flow start time.
-- An INSERT that sends '' for a column keeps ''. Loaders that name these
-- columns must send the name only when the source gives one (see
-- docs/flow-enrichment.md, section Loader that names the columns).
-- Run 04-endpoint-dict.sql first: with no loaded dictionary an INSERT fails.
ALTER TABLE flowlogs.flow_log ON CLUSTER default
    MODIFY COLUMN src_k8s_cluster String DEFAULT dictGetOrDefault('flowlogs.endpoint_dict', 'cluster', (cloud, srcaddr), start_time, ''),
    MODIFY COLUMN src_k8s_namespace String DEFAULT dictGetOrDefault('flowlogs.endpoint_dict', 'namespace', (cloud, srcaddr), start_time, ''),
    MODIFY COLUMN src_k8s_pod String DEFAULT dictGetOrDefault('flowlogs.endpoint_dict', 'pod', (cloud, srcaddr), start_time, ''),
    MODIFY COLUMN src_k8s_workload String DEFAULT dictGetOrDefault('flowlogs.endpoint_dict', 'workload', (cloud, srcaddr), start_time, ''),
    MODIFY COLUMN dst_k8s_cluster String DEFAULT dictGetOrDefault('flowlogs.endpoint_dict', 'cluster', (cloud, dstaddr), start_time, ''),
    MODIFY COLUMN dst_k8s_namespace String DEFAULT dictGetOrDefault('flowlogs.endpoint_dict', 'namespace', (cloud, dstaddr), start_time, ''),
    MODIFY COLUMN dst_k8s_pod String DEFAULT dictGetOrDefault('flowlogs.endpoint_dict', 'pod', (cloud, dstaddr), start_time, ''),
    MODIFY COLUMN dst_k8s_workload String DEFAULT dictGetOrDefault('flowlogs.endpoint_dict', 'workload', (cloud, dstaddr), start_time, ''),
    MODIFY COLUMN src_service String DEFAULT dictGetOrDefault('flowlogs.endpoint_dict', 'service', (cloud, srcaddr), start_time, ''),
    MODIFY COLUMN dst_service String DEFAULT dictGetOrDefault('flowlogs.endpoint_dict', 'service', (cloud, dstaddr), start_time, ''),
    MODIFY COLUMN src_instance String DEFAULT dictGetOrDefault('flowlogs.endpoint_dict', 'instance', (cloud, srcaddr), start_time, ''),
    MODIFY COLUMN dst_instance String DEFAULT dictGetOrDefault('flowlogs.endpoint_dict', 'instance', (cloud, dstaddr), start_time, '');
