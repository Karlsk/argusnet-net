-- 回滚为文档化无操作（no-op）：旧名称中的 conn/user/指纹无法从 sync-legacy:<id> 反推，
-- 无损还原不可行；新规范凭据由下一次 FullSync 重建，因此回滚时不做任何变更。
SELECT 1;
