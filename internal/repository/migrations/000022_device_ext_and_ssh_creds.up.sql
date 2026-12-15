-- 000022: Bastion SSH 凭据（AES-256-GCM 加密）与设备人工扩展属性表（与控制器 FullSync 隔离）

CREATE TABLE IF NOT EXISTS ssh_credentials (
    id               BIGSERIAL PRIMARY KEY,
    cred_name        VARCHAR(64) NOT NULL UNIQUE,
    ssh_port         INT NOT NULL DEFAULT 22,
    username         VARCHAR(64) NOT NULL,
    auth_type        VARCHAR(16) NOT NULL DEFAULT 'PASSWORD',
    encrypted_secret TEXT NOT NULL,
    privilege_level  VARCHAR(16) NOT NULL DEFAULT 'READ_ONLY',
    created_by       VARCHAR(64) NOT NULL DEFAULT '',
    created_at       TIMESTAMPTZ(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
    updated_at       TIMESTAMPTZ(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3)
);

CREATE TABLE IF NOT EXISTS device_ext_attrs (
    device_uid        VARCHAR(128) PRIMARY KEY,
    ssh_credential_id BIGINT REFERENCES ssh_credentials(id) ON DELETE SET NULL,
    mgmt_ip_override  VARCHAR(64) NOT NULL DEFAULT '',
    site_location     VARCHAR(128) NOT NULL DEFAULT '',
    owner_team        VARCHAR(64) NOT NULL DEFAULT '',
    custom_tags_jsonb JSONB NOT NULL DEFAULT '{}'::jsonb,
    updated_by        VARCHAR(64) NOT NULL DEFAULT '',
    created_at        TIMESTAMPTZ(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
    updated_at        TIMESTAMPTZ(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3)
);

CREATE INDEX IF NOT EXISTS idx_dev_ext_cred ON device_ext_attrs (ssh_credential_id);
CREATE INDEX IF NOT EXISTS idx_dev_ext_tags_gin ON device_ext_attrs USING GIN (custom_tags_jsonb);
