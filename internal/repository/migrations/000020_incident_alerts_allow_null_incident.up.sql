-- 000020_incident_alerts_allow_null_incident.up.sql
-- 支持未聚类的独立告警直接落盘，incident_id 允许为 NULL
ALTER TABLE incident_alerts ALTER COLUMN incident_id DROP NOT NULL;

-- 为未聚类独立告警增加唯一索引（同一个指纹在未归属事件时唯一，支持独立告警幂等 upsert）
CREATE UNIQUE INDEX IF NOT EXISTS uq_null_incident_alert_fingerprint 
ON incident_alerts (fingerprint) 
WHERE incident_id IS NULL;
