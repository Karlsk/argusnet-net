-- 000020_incident_alerts_allow_null_incident.down.sql
DROP INDEX IF EXISTS uq_null_incident_alert_fingerprint;
DELETE FROM incident_alerts WHERE incident_id IS NULL;
ALTER TABLE incident_alerts ALTER COLUMN incident_id SET NOT NULL;
