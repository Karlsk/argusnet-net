-- 第三批修复（04b 凭据命名）：旧同步凭据命名 sync:<conn>:<user>:<hash> 可能超过
-- cred_name 的 64 字符上限，且其指纹为无密钥 SHA256。统一改名为 sync-legacy:<id>；
-- 下一次 FullSync 会按新规范（密钥化 HMAC 指纹 + 长度截断）重建凭据行，并仅替换
-- updated_by='controller_sync' 的自动绑定，人工绑定不受影响。
UPDATE ssh_credentials
   SET cred_name = 'sync-legacy:' || id
 WHERE created_by = 'controller_sync'
   AND cred_name LIKE 'sync:%';
