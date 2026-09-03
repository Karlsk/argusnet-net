-- 000011_device_configs.down.sql: 回滚设备配置表

DROP TABLE IF EXISTS device_config_history CASCADE;
DROP TABLE IF EXISTS device_config_blobs CASCADE;
