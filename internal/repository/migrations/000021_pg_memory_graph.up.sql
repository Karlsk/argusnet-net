-- 000021_pg_memory_graph.up.sql
-- P2_spec_05 (PR V1-2A): PostgreSQL 17 graph persistence tables + snapshots extensions

CREATE TABLE IF NOT EXISTS graph_nodes (
    db_name     VARCHAR(64)    NOT NULL,
    uri         VARCHAR(256)   NOT NULL,
    label       VARCHAR(64)    NOT NULL DEFAULT '',
    labels      TEXT[]         NOT NULL DEFAULT '{}',
    props_jsonb JSONB          NOT NULL DEFAULT '{}'::jsonb,
    updated_at  TIMESTAMPTZ(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
    PRIMARY KEY (db_name, uri)
);

CREATE INDEX IF NOT EXISTS idx_graph_nodes_db_label
    ON graph_nodes (db_name, label);

CREATE INDEX IF NOT EXISTS idx_graph_nodes_props_gin
    ON graph_nodes USING GIN (props_jsonb);

CREATE TABLE IF NOT EXISTS graph_relations (
    db_name     VARCHAR(64)    NOT NULL,
    rel_type    VARCHAR(64)    NOT NULL,
    from_uri    VARCHAR(256)   NOT NULL,
    to_uri      VARCHAR(256)   NOT NULL,
    props_jsonb JSONB          NOT NULL DEFAULT '{}'::jsonb,
    updated_at  TIMESTAMPTZ(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
    PRIMARY KEY (db_name, rel_type, from_uri, to_uri)
);

CREATE INDEX IF NOT EXISTS idx_graph_rels_from
    ON graph_relations (db_name, from_uri);

CREATE INDEX IF NOT EXISTS idx_graph_rels_to
    ON graph_relations (db_name, to_uri);

ALTER TABLE snapshots
    ADD COLUMN IF NOT EXISTS graph_hash VARCHAR(64) NOT NULL DEFAULT '';

ALTER TABLE snapshots
    ADD COLUMN IF NOT EXISTS compressed_graph_blob BYTEA;
