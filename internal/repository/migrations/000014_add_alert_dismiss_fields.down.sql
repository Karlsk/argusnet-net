-- 000014_add_alert_dismiss_fields.down.sql
-- 回滚 incident_alerts 表的 dismissed_at 和 dismissed_by 字段

DROP INDEX IF EXISTS idx_incident_alerts_dismissed_at;
ALTER TABLE incident_alerts DROP COLUMN IF EXISTS dismissed_by;
ALTER TABLE incident_alerts DROP COLUMN IF EXISTS dismissed_at;
