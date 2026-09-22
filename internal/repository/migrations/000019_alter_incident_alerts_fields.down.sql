-- 000019_alter_incident_alerts_fields.down.sql

ALTER TABLE incident_alerts ALTER COLUMN name TYPE VARCHAR(128);
ALTER TABLE incident_alerts ALTER COLUMN entity_uri TYPE VARCHAR(256);
ALTER TABLE incident_alerts ALTER COLUMN provider_name TYPE VARCHAR(128);
ALTER TABLE incident_alerts ALTER COLUMN alert_id TYPE VARCHAR(64);
ALTER TABLE incident_alerts ALTER COLUMN fingerprint TYPE VARCHAR(64);
