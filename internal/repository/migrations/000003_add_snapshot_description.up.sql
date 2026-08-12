-- 为 snapshots 表增量添加 description 列
ALTER TABLE snapshots ADD COLUMN IF NOT EXISTS description TEXT;
