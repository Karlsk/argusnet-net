# spec 01 | Bastion & CMDB 扩展 — 设备人工扩展属性与 AES 加密 SSH 凭据管理

- **状态**：`冻结待实施`
- **篇号顺序**：01（预估工时：`1.0 人天`）
- **对应 PR**：`V1-1A`（见 `changelog/v5/spec/README.md` §2.1，Wave 2 首篇）
- **上位契约**：`设计文档/网络运维基础平台/03_内嵌SSH受控网关与WebSSH终端详细设计.md` §2.1；`P2_PRD` §3.1
- **前置依赖**：`P2_spec_07_migrate_analysis_and_impact_engine`（共享 `QueryTopologyPaged` 避免合并冲突，且 PG 迁移号承接 `spec_05` 的 `000021`）
- **下游消费者**：`P2_spec_02`（SSH 连接池按设备取凭据）、`P2_spec_04`（WebSSH 登录取凭据）、`P2_spec_13`/`19`（复用 `pkg/crypto` 加密）、`P2_spec_16`（V3 手动 CMDB 扩展）

## 1. 背景与范围

现有 `NetworkDigitalTwinPlatform (main)` 的设备台账全部由 SDN 控制器 `FullSync` 全量刷新写入，无法持久化保存设备登录 SSH 凭据关联、机房位置、责任人及自定义标签（否则下次同步即丢失）。本篇在 PostgreSQL 17 中独立沉淀 `ssh_credentials`（AES-256-GCM 加密）与 `device_ext_attrs`（与控制器同步隔离的扩展属性表），为后续只读 SSH 网关与 WebSSH 奠定安全数据基座。

本篇**不包含** SSH 建连与命令执行（留给 `spec_02`），**不包含**手动新增非控制器设备（留给 V3 `spec_16`）。

## 2. 本篇交付物表

| # | 交付物 | 落位 | 类型 |
|---|---|---|---|
| 1 | PG17 迁移脚本（凭据表与扩展属性表） | `internal/repository/migrations/000022_device_ext_and_ssh_creds.{up,down}.sql` | 新增 |
| 2 | 无内部依赖叶子包：AES-256-GCM 加解密工具与全局 `NormalizeDeviceUID`（彻底杜绝 `repository ↔ bastion` 循环导入） | `pkg/crypto/aes.go` + `pkg/utils/uri.go` | 新增/修改 |
| 3 | 凭据与设备扩展属性仓储（PG17 + 内存 Mock） | `internal/repository/bastion_repo.go` | 新增 |
| 4 | Bastion 统一配置项 (`BastionConfig`) 与 `applyEnvOverrides` (`BASTION_AES_KEY`) | `internal/config/config.go` + `configs/config.yaml` | 修改 |
| 5 | 凭据 CRUD & 设备扩展属性 Handler、操作人提取 helper 与路由 | `internal/api/handlers/device_ext.go` + `internal/api/handlers/auth_helper.go` + `internal/api/server.go` | 新增/修改 |
| 6 | 新增错误码段 `MM=06`（同步更新注释中的 `403`/`409` 与 `MM=06~08`） | `internal/api/response/response.go` | 修改 |
| 7 | 拓扑设备列表查询自动左联合入人工扩展属性 (`_ext`，通过 `WithAnalysisBastionRepo` 选项注入) | `internal/service/analysis_service.go` + `cmd/server/main.go` | 修改 |

## 3. 数据库设计

### 3.1 `ssh_credentials` 与 `device_ext_attrs`
- **迁移落位**：`internal/repository/migrations/000022_device_ext_and_ssh_creds.up.sql` & `.down.sql`
- **`ssh_credentials` 列清单**：
  - `id BIGSERIAL PRIMARY KEY`
  - `cred_name VARCHAR(64) NOT NULL UNIQUE`
  - `ssh_port INT NOT NULL DEFAULT 22`
  - `username VARCHAR(64) NOT NULL`
  - `auth_type VARCHAR(16) NOT NULL DEFAULT 'PASSWORD'`（枚举：`PASSWORD` / `PRIVATE_KEY`）
  - `encrypted_secret TEXT NOT NULL`（AES-256-GCM 密文 `base64(nonce|ciphertext)`）
  - `privilege_level VARCHAR(16) NOT NULL DEFAULT 'READ_ONLY'`（枚举：`READ_ONLY` / `READ_WRITE`）
  - `created_by VARCHAR(64) NOT NULL DEFAULT ''`、`created_at` / `updated_at TIMESTAMPTZ(3)`
- **`device_ext_attrs` 列清单**：
  - `device_uid VARCHAR(128) PRIMARY KEY`（**全局规范：统一存储去前缀的 `Device.serial_number`**，如 `NJ-SCT-R01`；所有入口均经 `utils.NormalizeDeviceUID` 自动剥离 `device:` 前缀，彻底消除带/不带前缀歧义）
  - `ssh_credential_id BIGINT REFERENCES ssh_credentials(id) ON DELETE SET NULL`
  - `mgmt_ip_override VARCHAR(64) NOT NULL DEFAULT ''`
  - `site_location VARCHAR(128) NOT NULL DEFAULT ''`
  - `owner_team VARCHAR(64) NOT NULL DEFAULT ''`
  - `custom_tags_jsonb JSONB NOT NULL DEFAULT '{}'::jsonb`（出口保证 `{}` 非 `null`）
  - `updated_by VARCHAR(64) NOT NULL DEFAULT ''`、`created_at` / `updated_at TIMESTAMPTZ(3)`
- **索引**：`idx_dev_ext_cred (ssh_credential_id)`、`idx_dev_ext_tags_gin USING GIN (custom_tags_jsonb)`

## 4. 冻结契约

### 4.1 导出符号（含防循环导入与鉴权提取骨架）
- 叶子包导出（`internal/repository`、`internal/bastion`、`internal/api/handlers` 均可安全单向导入，**杜绝 `repository ↔ bastion` 循环依赖**）：
  - `pkg/utils.NormalizeDeviceUID(raw string) string`（去首尾空白并 `strings.TrimPrefix(..., "device:")`）
  - `pkg/crypto.EncryptAESGCM(aesKey []byte, plaintext string) (string, error)` / `pkg/crypto.DecryptAESGCM(aesKey []byte, cipherB64 string) (string, error)`
- `repository.BastionRepository` 接口：`CreateCredential`、`UpdateCredential`、`DeleteCredential`、`GetCredential`、`ListCredentials`、`UpsertDeviceExtAttr`、`GetDeviceExtAttr`、`BatchGetDeviceExtAttrs`（`spec_02`/`04` 追加审计方法）
- 统一配置与操作人提取骨架（供 `spec_01`/`02`/`04`/`08`/`10` 复用）：

```go
// internal/config/config.go（须在 applyEnvOverrides 显式绑定 BASTION_AES_KEY）
type BastionConfig struct {
    AESKey              string `mapstructure:"aes_key"`               // 32 字节（支持 BASTION_AES_KEY 覆盖）
    EnforceReadonlyCred bool   `mapstructure:"enforce_readonly_cred"` // spec_02 默认 true
    PerDeviceQueueSize  int    `mapstructure:"per_device_queue_size"` // spec_02 默认 8
    QueueWaitTimeoutSec int    `mapstructure:"queue_wait_timeout_sec"`// spec_02 默认 15
    IdleTTLSec          int    `mapstructure:"idle_ttl_sec"`          // spec_02 默认 180
    CastDir             string `mapstructure:"cast_dir"`              // spec_04 默认 "data/casts"
    CastRetentionDays   int    `mapstructure:"cast_retention_days"`   // spec_04 默认 90
    WebSSHMaxPerDevice  int    `mapstructure:"webssh_max_per_device"` // spec_04 默认 3
}

// internal/api/handlers/auth_helper.go（对接 middleware/auth.go c.Set("currentUser", *auth.CustomClaims)）
func currentUsername(c *gin.Context) string {
    if v, ok := c.Get("currentUser"); ok {
        if claims, ok := v.(*auth.CustomClaims); ok && claims.Username != "" {
            return claims.Username
        }
    }
    return "system"
}
```
- `AnalysisService` 注入沿用既有函数式选项模式：`service.WithAnalysisBastionRepo(repo repository.BastionRepository)`；`QueryTopologyPaged` 批量调用 `BatchGetDeviceExtAttrs` 时，若仓储查询失败仅记录 `slog.Warn` 并降级继续返回拓扑，绝不阻断拓扑查询；UID 提取优先 `serial_number` 其次 `utils.NormalizeDeviceUID(uri)`。

### 4.2 路由契约
- `GET /api/v1/bastion/credentials`、`POST /api/v1/bastion/credentials`、`PUT /api/v1/bastion/credentials/:id`、`DELETE /api/v1/bastion/credentials/:id`
- `GET /api/v1/devices/:uid/ext`、`PUT /api/v1/devices/:uid/ext`
- 统一响应：`response.OK(c, data)` / `response.Created(c, data)` / `response.Fail(c, httpCode, errCode, msg)`

### 4.3 错误语义
- `404061` (`CodeBastionCredentialNotFound`)：凭据不存在
- `400062` (`CodeBastionCredentialInUse`)：删除已被设备绑定的凭据时若未传 `force=true` 返回 HTTP 400
- `400001` (`CodeBadRequest`)：端口不在 `1~65535`、`auth_type` 或 `privilege_level` 非法

### 4.4 SQL 契约
- `device_ext_attrs` 写入使用 `INSERT INTO device_ext_attrs (...) VALUES ($1...) ON CONFLICT (device_uid) DO UPDATE SET ...`；
- 更新凭据时若入参 `secret == ""`，SQL 不更新 `encrypted_secret` 列，保留原密文。

## 5. 行为语义

- **强制脱敏铁律**：所有凭据 GET/LIST 接口结构体中 `EncryptedSecret` 使用 `json:"-"`，仅输出布尔字段 `has_secret: true`，任何日志与 API 严禁打印明文密码或私钥；
- **同步绝不覆盖**：执行控制器 `FullSync` 清空重写拓扑后，查询设备详情仍自动合入 PG17 `device_ext_attrs` 中的机房、责任人与绑定凭据；
- **密钥校验**：启动时校验 `bastion.aes_key`（支持环境变量 `BASTION_AES_KEY`）长度必须为 32 字节（AES-256），未配置时服务日志告警并拒绝写入凭据。

## 6. 任务清单（TDD 粒度）

- [ ] T1: 编写 `000022_device_ext_and_ssh_creds.{up,down}.sql` 迁移脚本与 `pkg/crypto/aes.go` + `pkg/utils/uri.go` (`NormalizeDeviceUID`) + 单元测试
- [ ] T2: 实现 `internal/repository/bastion_repo.go`（PG17 实现 + 内存 Mock 实现）及 `bastion_repo_test.go`
- [ ] T3: 在 `internal/api/response/response.go` 注册 `MM=06` 错误码，实现 `auth_helper.go`、`device_ext.go` Handler 与路由挂载
- [ ] T4: 修改 `internal/service/analysis_service.go`（通过 `WithAnalysisBastionRepo` 注入，在 `QueryTopologyPaged` 查询 `label == "Device"` 时批量调用 `BatchGetDeviceExtAttrs` 合入 `_ext` 扩展属性，查询失败降级告警）与 `cmd/server/main.go` 注入仓储
- [ ] T5: 执行 `go build ./... && go test -race ./... && PATH="$(go env GOPATH)/bin:$PATH" golangci-lint run --timeout=5m`

## 7. 文档同步

- [ ] `AGENTS.md` & `CLAUDE.md`：目录地图增加 `pkg/crypto/` 与 `bastion_repo.go`
- [ ] Swagger 注解更新 `/api/v1/bastion/credentials` 与 `/api/v1/devices/:uid/ext`
- [ ] `changelog/v5/spec/README.md`：`V1-1A` 勾选 `[x]`

## 8. 测试清单

| 测试点 | 落位 | 关键断言 |
|---|---|---|
| AES-256-GCM 加解密随机 Nonce 与防篡改 | `pkg/crypto/aes_test.go` | 同明文两次加密密文不同；篡改任意字节解密报错 |
| 凭据 CRUD 脱敏与空密钥保留原值 | `internal/api/handlers/device_ext_test.go` | 响应 JSON 不含明文/密文字段，仅含 `has_secret:true` |
| 扩展属性 Upsert 与控制器同步不覆盖 | `internal/repository/bastion_repo_test.go` | `custom_tags_jsonb` 默认 `{}`；重新同步后扩展字段完整保留 |

## 9. 验收门

- [ ] `go build ./... && go test -race ./pkg/crypto/... ./pkg/utils/... ./internal/repository/... ./internal/api/handlers/... ./internal/service/...` 全绿
- [ ] `000022` 迁移 up/down 可逆通过
- [ ] `pkg/crypto` 与新增 handler 覆盖率 `≥ 80%`
- [ ] 凭据接口 JSON 响应手工检查零密钥泄漏

## 10. 可提交节点

- 建议 commit：`feat(bastion): add device ext attrs and AES-256 encrypted SSH credentials（spec 01，PR V1-1A）`
