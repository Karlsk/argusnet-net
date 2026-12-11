-- 000021_pg_memory_graph.down.sql
-- P2_spec_05 (PR V1-2A): Reverse migration for PG17 graph persistence tables and snapshots extensions

DROP TABLE IF EXISTS graph_relations;
DROP TABLE IF EXISTS graph_nodes;

ALTER TABLE snapshots
    DROP COLUMN IF EXISTS compressed_graph_blob;

ALTER TABLE snapshots
    DROP COLUMN IF EXISTS graph_hash;
