-- 000013_add_correlation_rule_prefix.up.sql
-- 为 alert_correlation_rules 事件关联收敛规则表增加 incident_prefix 事件前缀字段

ALTER TABLE alert_correlation_rules ADD COLUMN IF NOT EXISTS incident_prefix VARCHAR(128);

-- 更新预置规则带有标准场景前缀
UPDATE alert_correlation_rules SET incident_prefix = '[骨干风暴]' WHERE id = 'rule-backbone-storm' AND (incident_prefix IS NULL OR incident_prefix = '');
UPDATE alert_correlation_rules SET incident_prefix = '[切片劣化]' WHERE id = 'rule-srv6-slice-degrade' AND (incident_prefix IS NULL OR incident_prefix = '');
