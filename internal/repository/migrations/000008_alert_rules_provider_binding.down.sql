-- 000008_alert_rules_provider_binding.down.sql
ALTER TABLE alert_filter_rules DROP COLUMN IF EXISTS provider_ids;
ALTER TABLE alert_correlation_rules DROP COLUMN IF EXISTS provider_ids;
ALTER TABLE incident_alerts DROP COLUMN IF EXISTS provider_id;
ALTER TABLE incident_alerts DROP COLUMN IF EXISTS provider_name;
