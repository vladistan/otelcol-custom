-- Restores the plain default of the 12 name columns. Stored rows stay as they are.
ALTER TABLE flowlogs.flow_log ON CLUSTER default
    MODIFY COLUMN src_k8s_cluster String DEFAULT '',
    MODIFY COLUMN src_k8s_namespace String DEFAULT '',
    MODIFY COLUMN src_k8s_pod String DEFAULT '',
    MODIFY COLUMN src_k8s_workload String DEFAULT '',
    MODIFY COLUMN dst_k8s_cluster String DEFAULT '',
    MODIFY COLUMN dst_k8s_namespace String DEFAULT '',
    MODIFY COLUMN dst_k8s_pod String DEFAULT '',
    MODIFY COLUMN dst_k8s_workload String DEFAULT '',
    MODIFY COLUMN src_service String DEFAULT '',
    MODIFY COLUMN dst_service String DEFAULT '',
    MODIFY COLUMN src_instance String DEFAULT '',
    MODIFY COLUMN dst_instance String DEFAULT '';
