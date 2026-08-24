-- 000009_alert_dedup_rules.up.sql
-- 数据源专属告警去重与指纹策略独立专表

CREATE TABLE IF NOT EXISTS alert_dedup_rules (
    id                   VARCHAR(64) PRIMARY KEY,
    provider_id          VARCHAR(64) NOT NULL UNIQUE, -- 每个数据源最多配置一条定制去重策略
    enabled              BOOLEAN NOT NULL DEFAULT TRUE,
    dedup_window_minutes INT NOT NULL DEFAULT 3,
    fingerprint_fields   TEXT[] NOT NULL,
    ignored_labels       TEXT[] NOT NULL DEFAULT '{}',
    description          TEXT,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_alert_dedup_rules_provider_id ON alert_dedup_rules(provider_id);
