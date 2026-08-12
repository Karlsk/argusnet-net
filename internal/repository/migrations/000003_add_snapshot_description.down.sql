-- 回滚 snapshots 表 description 列
ALTER TABLE snapshots DROP COLUMN IF EXISTS description;
