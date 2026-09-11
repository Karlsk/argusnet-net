-- 000017_add_password_hash.up.sql: 为 users 表增加本地认证密码哈希字段
ALTER TABLE users ADD COLUMN IF NOT EXISTS password_hash TEXT;
