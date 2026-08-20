-- 000006_alert_rules.up.sql
-- 创建告警前置过滤规则与事件关联规则独立专表

-- 1. 告警前置过滤与静默规则表
CREATE TABLE IF NOT EXISTS alert_filter_rules (
    id             VARCHAR(64) PRIMARY KEY,
    name           VARCHAR(128) NOT NULL,
    enabled        BOOLEAN NOT NULL DEFAULT TRUE,
    sources        TEXT[],
    alert_names    TEXT[],
    severities     VARCHAR(32)[],
    entity_pattern VARCHAR(256),
    label_match    JSONB,
    action         VARCHAR(32) NOT NULL DEFAULT 'drop',
    hit_count      BIGINT NOT NULL DEFAULT 0,
    description    TEXT,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- 2. 事件多源关联与收敛规则表
CREATE TABLE IF NOT EXISTS alert_correlation_rules (
    id             VARCHAR(64) PRIMARY KEY,
    name           VARCHAR(128) NOT NULL,
    enabled        BOOLEAN NOT NULL DEFAULT TRUE,
    alert_names    TEXT[] NOT NULL,
    group_by       VARCHAR(32) NOT NULL DEFAULT 'device',
    window_minutes INT NOT NULL DEFAULT 0,
    description    TEXT,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- 3. 预置默认生产级过滤规则
INSERT INTO alert_filter_rules (id, name, enabled, label_match, action, description)
VALUES 
    ('filter-test-env', '自动过滤测试与沙箱环境告警 (env=test/dev)', TRUE, '{"env": "test"}', 'drop', '当告警标签中包含 env=test 时，判定为沙箱测试噪音直接前置丢弃'),
    ('filter-info-level', '静默普通信息级别探测告警 (Severity=INFO)', TRUE, NULL, 'drop', '日常探针心跳与正常信息通知不触发 Incident 生成')
ON CONFLICT (id) DO NOTHING;

-- 4. 预置默认生产级事件关联收敛规则
INSERT INTO alert_correlation_rules (id, name, enabled, alert_names, group_by, window_minutes, description)
VALUES
    ('rule-backbone-storm', '核心骨干链路与协议连锁风暴收敛', TRUE, ARRAY['LinkDown', 'ISISAdjacencyLoss', 'BGPSessionFlap', 'HighDropRate'], 'device', 3, '当同一设备发生物理链路中断且伴随 ISIS/BGP 协议会话丢失时，自动收敛为单一核心事件 (3分钟短窗口)'),
    ('rule-srv6-slice-degrade', 'SRv6 业务切片 SLA 性能劣化级联收敛', TRUE, ARRAY['SliceBandwidthViolation', 'SliceLatencyViolation', 'SliceDropRateHigh'], 'slice', 15, '针对同一网络切片的多项 SLA 指标越限告警，自动聚合至对应业务切片事件 (15分钟长窗口)')
ON CONFLICT (id) DO NOTHING;
