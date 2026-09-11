-- 000014_add_alert_dismiss_fields.up.sql
-- 为 incident_alerts 事件告警明细表增加 dismissed_at 和 dismissed_by 字段

ALTER TABLE incident_alerts ADD COLUMN IF NOT EXISTS dismissed_at TIMESTAMPTZ;
ALTER TABLE incident_alerts ADD COLUMN IF NOT EXISTS dismissed_by VARCHAR(64);

CREATE INDEX IF NOT EXISTS idx_incident_alerts_dismissed_at ON incident_alerts(dismissed_at);
