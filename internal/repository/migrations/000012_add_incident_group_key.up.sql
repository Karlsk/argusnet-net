-- 000012_add_incident_group_key.up.sql
-- 为 incidents 聚合事件表增加 rule_id 与 group_key 动态收敛键支持

ALTER TABLE incidents ADD COLUMN IF NOT EXISTS rule_id VARCHAR(64);
ALTER TABLE incidents ADD COLUMN IF NOT EXISTS group_key VARCHAR(256);

CREATE INDEX IF NOT EXISTS idx_incidents_group_key ON incidents(group_key);
CREATE INDEX IF NOT EXISTS idx_incidents_rule_id ON incidents(rule_id);
