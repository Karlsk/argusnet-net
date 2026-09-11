-- 000015_add_alert_id.down.sql
-- 回滚 incident_alerts 表的 alert_id 字段

DROP INDEX IF EXISTS idx_incident_alerts_alert_id;
ALTER TABLE incident_alerts DROP COLUMN IF EXISTS alert_id;
