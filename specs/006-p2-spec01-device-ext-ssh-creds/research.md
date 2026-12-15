# Research & Design Decisions: P2_spec_01 (V1-1A)

## 1. 防循环依赖叶子包拆分

- **决策**: 将 `EncryptAESGCM` / `DecryptAESGCM` 置于 `pkg/crypto/aes.go`，将 `NormalizeDeviceUID` 置于 `pkg/utils/uri.go`。
- **理由**: `internal/repository`、`internal/service`、`internal/api/handlers` 以及后续 `internal/bastion`（`spec_02`、`spec_04`）均需使用 UID 归一化与加解密能力。放在 `pkg/` 叶子包内确保严格单向依赖，零循环导入。

## 2. AES-256-GCM 实现细节

- 密钥长度硬校验：`len(aesKey) != 32` 立即返回 `ErrInvalidAESKeyLength`（明确不静默截断或补零）。
- 加密流程：`aes.NewCipher(aesKey)` → `cipher.NewGCM(block)` → `io.ReadFull(rand.Reader, nonce)`（12 字节随机 Nonce）→ `gcm.Seal(nonce, nonce, []byte(plaintext), nil)` → `base64.StdEncoding.EncodeToString(sealed)`。
- 解密流程：Base64 解码 → 校验 `len(raw) >= gcm.NonceSize()` → `gcm.Open(nil, raw[:nonceSize], raw[nonceSize:], nil)` → 任何字节篡改均返回 GCM 认证失败错误。

## 3. `BastionRepository` 接口设计与删除保护语义

- **8 个核心方法**（完全对齐 `P2_spec_01 §4.1`）：
  1. `CreateCredential(ctx context.Context, cred *SSHCredential) error`（回填生成 `ID`、`CreatedAt`、`UpdatedAt`、`HasSecret`）
  2. `UpdateCredential(ctx context.Context, cred *SSHCredential) error`（`cred.EncryptedSecret == ""` 时 SQL 不更新 `encrypted_secret` 列，保留原密文）
  3. `DeleteCredential(ctx context.Context, id int64, force bool) error`（若 `!force`，先查询 `SELECT COUNT(*) FROM device_ext_attrs WHERE ssh_credential_id = $1`，计数 > 0 返回 `ErrBastionCredentialInUse`；若 `force == true`，直接执行 `DELETE FROM ssh_credentials WHERE id = $1`，由 PG 外键 `ON DELETE SET NULL` 自动解除设备绑定，内存实现同步置空对应设备 `SSHCredentialID = nil`）
  4. `GetCredential(ctx context.Context, id int64) (*SSHCredential, error)`
  5. `ListCredentials(ctx context.Context) ([]*SSHCredential, error)`（按 `id ASC` 稳定排序）
  6. `UpsertDeviceExtAttr(ctx context.Context, attr *DeviceExtAttr) error`（`utils.NormalizeDeviceUID`，`CustomTags` 为 nil 时归一化为 `{}`，`ON CONFLICT (device_uid) DO UPDATE`）
  7. `GetDeviceExtAttr(ctx context.Context, deviceUID string) (*DeviceExtAttr, error)`（未找到返回 `ErrDeviceExtAttrNotFound`，Handler 层可按需返回默认空 `DeviceExtAttr{DeviceUID: uid, CustomTags: map[string]any{}}` 使前端回显无报错）
  8. `BatchGetDeviceExtAttrs(ctx context.Context, deviceUIDs []string) (map[string]*DeviceExtAttr, error)`（批量归一化去重，空切片直接返回空 map，PG 使用 `WHERE device_uid = ANY($1)` 单次查询，结果键统一为规范化 `device_uid`）

- **唯一键冲突处理**: PG 中 `cred_name UNIQUE` 触发 `pgconn.PgError` (`Code == "23505"`) 时映射为哨兵错误 `ErrBastionCredentialDuplicate`；内存实现同样校验 `cred_name` 唯一性，Handler 映射为 HTTP 400/409 业务错误。

## 4. `DeviceExtHandler` 密钥校验与脱敏策略

- **AES 密钥校验**：
  - `cmd/server/main.go` 启动时检查 `len(cfg.Bastion.AESKey) != 32` 时输出 `slog.Warn("bastion.aes_key is not configured or not 32 bytes; SSH credential writes will be rejected", ...)`（绝不打印密钥内容！）。
  - `DeviceExtHandler` 在 `CreateCredential`（必填 `secret`）与 `UpdateCredential`（仅当 `req.Secret != ""` 需要加密时）校验 `len(h.aesKey) == 32`，不满足时返回 HTTP 500 或 400（采用 `http.StatusServiceUnavailable` / `http.StatusBadRequest` + 明确提示 `"bastion AES-256 key is not configured (must be 32 bytes)"`，不落盘任何明文）。注意：当 `UpdateCredential` 的 `req.Secret == ""` 时不触碰密文列，允许更新端口/用户名/权限等非密钥字段。
- **字段校验**：
  - `cred_name`、`username` 非空；创建时 `secret` 非空；
  - `ssh_port` 缺省（0）时默认 `22`，显式传负值或 `> 65535` 返回 `400` + `CodeBadRequest (400001)`；
  - `auth_type` 缺省时默认 `"PASSWORD"`，仅允许 `"PASSWORD"` | `"PRIVATE_KEY"`；
  - `privilege_level` 缺省时默认 `"READ_ONLY"`，仅允许 `"READ_ONLY"` | `"READ_WRITE"`；
  - `PUT /api/v1/devices/:uid/ext` 若指定非空 `ssh_credential_id`，先通过 `GetCredential` 验证凭据存在，不存在返回 `404` + `CodeBastionCredentialNotFound (404061)`。

## 5. `AnalysisService.QueryTopologyPaged` 锁纪律与 `_ext` 合入

- 仅当 `label == "Device"` 且 `s.bastionRepo != nil` 且 `len(results) > 0` 时执行批量左联合入。
- 为遵守 `AGENTS.md` “禁止在 `GraphLock` 锁内执行外部网络阻塞 I/O”，将 `s.lock.RLock()` / `s.lock.RUnlock()` 收敛在图查询辅助闭包/块内，释放读锁后再执行 `s.bastionRepo.BatchGetDeviceExtAttrs(ctx, uids)`。
- 每个设备节点 UID 提取规则（严格对齐 `P2_spec_01 §4.1`）：
  1. 优先读取 `props["serial_number"]`（非空字符串经 `utils.NormalizeDeviceUID`）；
  2. 其次读取 `utils.NormalizeDeviceUID(uri)`。
- 命中扩展属性时写入 `props["_ext"] = extAttr`；若 `BatchGetDeviceExtAttrs` 返回错误，仅输出 `slog.Warn("batch get device ext attrs failed, degrading gracefully", "error", err)` 并正常返回拓扑结果。
