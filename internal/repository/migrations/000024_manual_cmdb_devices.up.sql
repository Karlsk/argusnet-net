CREATE TABLE manual_cmdb_devices (
    id BIGSERIAL PRIMARY KEY,
    device_uri VARCHAR(128) NOT NULL UNIQUE,
    serial_number VARCHAR(128) NOT NULL UNIQUE,
    hostname VARCHAR(128) NOT NULL,
    management_ip VARCHAR(64) NOT NULL,
    vendor VARCHAR(64) NOT NULL DEFAULT '',
    model VARCHAR(64) NOT NULL DEFAULT '',
    device_type VARCHAR(32) NOT NULL DEFAULT 'Edge',
    os_version VARCHAR(64) NOT NULL DEFAULT '',
    source_mode VARCHAR(24) NOT NULL DEFAULT 'MANUAL',
    is_manual_locked BOOLEAN NOT NULL DEFAULT FALSE,
    locked_fields JSONB NOT NULL DEFAULT '[]'::jsonb,
    extra_props_jsonb JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_by VARCHAR(64) NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
    updated_at TIMESTAMPTZ(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
    CHECK (device_uri = 'device:' || serial_number AND length(serial_number) BETWEEN 1 AND 121),
    CHECK (source_mode IN ('MANUAL','CSV_IMPORT','JSON_IMPORT')),
    CHECK (jsonb_typeof(locked_fields) = 'array' AND jsonb_typeof(extra_props_jsonb) = 'object')
);
CREATE INDEX idx_manual_cmdb_ip ON manual_cmdb_devices (management_ip);
CREATE INDEX idx_manual_cmdb_vendor ON manual_cmdb_devices (vendor, device_type);
