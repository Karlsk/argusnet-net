-- 000013_add_correlation_rule_prefix.down.sql
-- 回滚 alert_correlation_rules 表的 incident_prefix 字段

ALTER TABLE alert_correlation_rules DROP COLUMN IF EXISTS incident_prefix;
