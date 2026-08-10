-- V4: 新增动态系统配置表 system_configs
CREATE TABLE IF NOT EXISTS system_configs (
    key         VARCHAR(255) PRIMARY KEY,
    value       JSONB NOT NULL,
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
