-- Reader account of the dictionary: SELECT on the range view, nothing else.
-- The view in 03 runs with the rights of its definer, so the reader needs no
-- grant on the table behind it. The database owners replace the
-- authentication with a managed credential.
CREATE USER IF NOT EXISTS flow_dict_reader IDENTIFIED WITH no_password HOST LOCAL;
GRANT SELECT ON flowlogs.endpoint_range_v TO flow_dict_reader;
