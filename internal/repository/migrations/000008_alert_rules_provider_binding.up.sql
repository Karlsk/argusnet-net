-- 000008_alert_rules_provider_binding.up.sql
-- 告警过滤规则与事件关联收敛规则增加数据源 (provider_ids) 字段支持

ALTER TABLE alert_filter_rules ADD COLUMN IF NOT EXISTS provider_ids TEXT[];
ALTER TABLE alert_correlation_rules ADD COLUMN IF NOT EXISTS provider_ids TEXT[];

-- 告警事件明细表增加数据源实例溯源标识
ALTER TABLE incident_alerts ADD COLUMN IF NOT EXISTS provider_id VARCHAR(64);
ALTER TABLE incident_alerts ADD COLUMN IF NOT EXISTS provider_name VARCHAR(128);
