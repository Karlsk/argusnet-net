-- 000007_data_providers.up.sql: 数据源提供商（Data Providers）独立专表

CREATE TABLE IF NOT EXISTS data_providers (
    id            VARCHAR(64) PRIMARY KEY,
    name          VARCHAR(128) NOT NULL,
    provider_type VARCHAR(32) NOT NULL,       -- 'kafka', 'prometheus', 'webhook', 'zabbix'
    category      VARCHAR(32) NOT NULL,       -- 'alert', 'topology', 'metric'
    enabled       BOOLEAN NOT NULL DEFAULT TRUE,
    config        JSONB NOT NULL DEFAULT '{}',-- 特定技术配置 (如 brokers, topic, group_id 等)
    status        VARCHAR(32) NOT NULL DEFAULT 'IDLE', -- 'HEALTHY', 'ERROR', 'DISCONNECTED', 'IDLE'
    last_sync_at  TIMESTAMPTZ,
    last_error    TEXT,
    description   TEXT,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_data_providers_category ON data_providers(category);
CREATE INDEX IF NOT EXISTS idx_data_providers_enabled ON data_providers(enabled);

-- 预置示例 Kafka 拓扑与告警数据源
INSERT INTO data_providers (id, name, provider_type, category, enabled, config, description)
VALUES 
(
    'prov-kafka-topology-default',
    '网络拓扑变更 Kafka 数据源',
    'kafka',
    'topology',
    false,
    '{"brokers":"172.17.1.224:9092","topic":"external-sync-events","group_id":"network-twin-sync"}',
    '从外部 Kafka 消息队列消费网络设备与链路变更事件，驱动 Neo4j 拓扑图增量同步'
),
(
    'prov-kafka-alert-default',
    '监控告警实时流 Kafka 数据源',
    'kafka',
    'alert',
    false,
    '{"brokers":"172.17.1.224:9092","topic":"network-alerts","group_id":"network-twin-alerts"}',
    '从外部网络监控系统消费原始告警报文，自动执行前置过滤、滑动指纹去重与多源事件收敛'
)
ON CONFLICT (id) DO NOTHING;

-- 修复 schema_versions 表的 version 列为 BIGINT 以支持 uint32 哈希
ALTER TABLE schema_versions ALTER COLUMN version TYPE BIGINT;
