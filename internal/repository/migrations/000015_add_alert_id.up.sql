-- 000015_add_alert_id.up.sql
-- 为 incident_alerts 事件告警明细表增加 alert_id (告警单实例全局唯一标识) 字段

ALTER TABLE incident_alerts ADD COLUMN IF NOT EXISTS alert_id VARCHAR(64);

CREATE INDEX IF NOT EXISTS idx_incident_alerts_alert_id ON incident_alerts(alert_id);
