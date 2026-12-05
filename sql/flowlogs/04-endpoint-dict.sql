-- Lookup of workload names by address and time. A lookup passes the cloud,
-- the address and the flow START time; a time that no range covers gives
-- the default. A range that starts at the lookup time wins over the one
-- that ends at it (range_lookup_strategy 'max').
-- The dictionary loads at start (dictionaries_lazy_load = 0) and reloads
-- every 30 to 90 seconds.
CREATE DICTIONARY IF NOT EXISTS flowlogs.endpoint_dict ON CLUSTER default
(
    cloud      String,
    addr       String,
    valid_from DateTime,
    valid_to   Nullable(DateTime),
    cluster    String,
    namespace  String,
    pod        String,
    workload   String,
    service    String,
    instance   String
)
PRIMARY KEY cloud, addr
SOURCE(CLICKHOUSE(DB 'flowlogs' TABLE 'endpoint_range_v' USER 'flow_dict_reader'))
LAYOUT(COMPLEX_KEY_RANGE_HASHED(range_lookup_strategy 'max'))
RANGE(MIN valid_from MAX valid_to)
LIFETIME(MIN 30 MAX 90);
