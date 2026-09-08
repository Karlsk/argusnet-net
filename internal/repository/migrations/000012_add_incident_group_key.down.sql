-- 000012_add_incident_group_key.down.sql
-- 回滚 incidents 表的 rule_id 与 group_key 字段

DROP INDEX IF EXISTS idx_incidents_group_key;
DROP INDEX IF EXISTS idx_incidents_rule_id;

ALTER TABLE incidents DROP COLUMN IF EXISTS rule_id;
ALTER TABLE incidents DROP COLUMN IF EXISTS group_key;
