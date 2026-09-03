-- 000011_device_configs.up.sql: 设备配置版本库（基于 Hash 去重的内容寻址存储）

-- 1. 配置内容表：全库相同配置只存 1 份
CREATE TABLE IF NOT EXISTS device_config_blobs (
    config_hash     VARCHAR(64) PRIMARY KEY,        -- SHA-256 内容哈希
    content         TEXT NOT NULL,                  -- 原始配置文本
    content_size    INT NOT NULL,                   -- 原始字节大小
    line_count      INT NOT NULL,                   -- 配置行数
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_config_blobs_created_at ON device_config_blobs (created_at);

-- 2. 设备配置同步/快照引用历史表
CREATE TABLE IF NOT EXISTS device_config_history (
    id              BIGSERIAL PRIMARY KEY,
    device_uri      VARCHAR(255) NOT NULL,          -- 设备 URI (如 device:NJ-SCT-R01)
    device_name     VARCHAR(128) NOT NULL,          -- 设备名
    snapshot_name   VARCHAR(128),                   -- 关联快照名称 (可选)
    sync_id         VARCHAR(64),                    -- 关联同步批次 ID
    config_hash     VARCHAR(64) NOT NULL REFERENCES device_config_blobs(config_hash),
    collected_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_config_history_device_uri ON device_config_history (device_uri);
CREATE INDEX IF NOT EXISTS idx_config_history_snapshot ON device_config_history (snapshot_name);
CREATE INDEX IF NOT EXISTS idx_config_history_collected_at ON device_config_history (collected_at DESC);
