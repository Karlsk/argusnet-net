-- 000019_alter_incident_alerts_fields.up.sql
-- 解决复杂网络告警（如 ISIS、BGP、遥测告警名称携带丰富上下文参数）长度超过 128 字符导致的持久化失败问题

ALTER TABLE incident_alerts ALTER COLUMN name TYPE TEXT;
ALTER TABLE incident_alerts ALTER COLUMN entity_uri TYPE TEXT;
ALTER TABLE incident_alerts ALTER COLUMN provider_name TYPE TEXT;
ALTER TABLE incident_alerts ALTER COLUMN alert_id TYPE VARCHAR(256);
ALTER TABLE incident_alerts ALTER COLUMN fingerprint TYPE VARCHAR(256);
