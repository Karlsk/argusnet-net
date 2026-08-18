-- V4: 告警治理与事件中心持久化
-- 包含: incidents (聚合事件表), incident_alerts (事件收敛告警明细表)

CREATE TABLE IF NOT EXISTS incidents (
    id            VARCHAR(64) PRIMARY KEY,
    title         TEXT NOT NULL,
    severity      VARCHAR(16) NOT NULL,
    primary_uri   VARCHAR(256) NOT NULL,
    affected_uris JSONB NOT NULL DEFAULT '[]',
    status        VARCHAR(32) NOT NULL DEFAULT 'open',
    window_start  TIMESTAMPTZ NOT NULL,
    window_end    TIMESTAMPTZ NOT NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_incidents_status ON incidents(status);
CREATE INDEX IF NOT EXISTS idx_incidents_updated_at ON incidents(updated_at);
CREATE INDEX IF NOT EXISTS idx_incidents_primary_uri ON incidents(primary_uri);

CREATE TABLE IF NOT EXISTS incident_alerts (
    id            BIGSERIAL PRIMARY KEY,
    incident_id   VARCHAR(64) NOT NULL REFERENCES incidents(id) ON DELETE CASCADE,
    fingerprint   VARCHAR(64) NOT NULL,
    entity_uri    VARCHAR(256) NOT NULL,
    entity_type   VARCHAR(64) NOT NULL DEFAULT 'Device',
    source        VARCHAR(32) NOT NULL,
    name          VARCHAR(128) NOT NULL,
    severity      VARCHAR(16) NOT NULL,
    count         INTEGER NOT NULL DEFAULT 1,
    flap_count    INTEGER NOT NULL DEFAULT 0,
    labels        JSONB NOT NULL DEFAULT '{}',
    description   TEXT,
    started_at    TIMESTAMPTZ NOT NULL,
    last_seen_at  TIMESTAMPTZ NOT NULL,
    CONSTRAINT uq_incident_fingerprint UNIQUE(incident_id, fingerprint)
);

CREATE INDEX IF NOT EXISTS idx_incident_alerts_incident_id ON incident_alerts(incident_id);
CREATE INDEX IF NOT EXISTS idx_incident_alerts_fingerprint ON incident_alerts(fingerprint);
CREATE INDEX IF NOT EXISTS idx_incident_alerts_entity_uri ON incident_alerts(entity_uri);
