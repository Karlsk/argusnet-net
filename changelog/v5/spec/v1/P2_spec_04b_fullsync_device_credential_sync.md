# spec 04b | 受控 SSH 网关增强 — FullSync 自动同步控制器设备 SSH 凭据与无侵入分离接入

- **状态**：`冻结待实施`
- **篇号顺序**：04b（预估工时：`0.5 ~ 1.0 人天`）
- **对应 PR**：`V1-1E`（见 `changelog/v5/spec/README.md` §2.1）
- **上位契约**：[AGENTS.md](../../../AGENTS.md) (`v2.0.0`) 安全脱敏与跨层隔离红线；`P2_spec_01` 表结构与 AES-256-GCM 加密契约
- **前置依赖**：`P2_spec_01_device_ext_and_ssh_credentials`（`V1-1A`，复用 `000022` `ssh_credentials`/`device_ext_attrs` 与 `pkg/crypto.EncryptAESGCM`）
- **下游消费者**：`P2_spec_02`（AI 只读 SSH 池免手工建凭据）、`P2_spec_04`（WebSSH 开箱即连）、`P2_spec_18`（无控制器/回退 SSH 自动配置备份）

## 1. 背景与范围

在 `spec_01` 中，平台将易变的控制器拓扑同步（`GraphDB`）与敏感的 SSH 凭据及运维扩展属性（`ssh_credentials`、`device_ext_attrs`）做了物理表隔离，避免了 `FullSync` 清库重建时冲毁凭据绑定与机房/责任人字段。但在已对接 SDN 控制器且控制器本身托管了设备登录凭据的场景下，若仍要求运维对几百台设备逐台手工录入凭据并绑定 `device_ext_attrs`，上线成本过高。

本篇在**完全保留 `spec_01` 分离架构**的前提下，为 `SyncService.FullSync` 增加优雅、可选的设备 SSH 凭据自动同步通道：
1. 在 `internal/connector` 定义可选能力接口 `DeviceCredentialFetcher`（沿用既有 `DeviceConfigFetcher` 模式，不侵入 `Connector` 主接口）；
2. 在 `ControllerConnector` 实现该接口，支持从控制器设备列表或可选凭据端点提取设备 SSH 凭据（严禁将任何明文密码写入 `Resource.Properties` 或 `GraphDB`）；
3. 在 `SyncService.FullSync` **释放 `GraphLock` 之后**执行凭据加密落盘与安全绑定：按同账号/同密码指纹自动去重入库 `ssh_credentials`（`created_by = 'controller_sync'`），并仅在设备尚未被运维手工绑定凭据时自动写入 `device_ext_attrs.ssh_credential_id`，绝不覆盖运维手工配置的只读凭据及其他扩展字段。

本篇**不包含**新增 PostgreSQL 数据表或迁移脚本，**不包含**前端页面改动（同步生成的凭据直接复用于 `spec_04` 的 `/bastion` 凭据管理页与 `spec_16` 的 `/cmdb/devices` 资产页展示），**不包含**控制器侧密码反向写回。

## 2. 本篇交付物表

| # | 交付物 | 落位（基于 `NetworkDigitalTwinPlatform main` 真实目录） | 类型 |
|---|---|---|---|
| 1 | 可选连接器扩展接口 `DeviceCredentialFetcher` 与 `DeviceCredentialRecord` | `internal/connector/interface.go` | 修改 |
| 2 | `ControllerConnector` 凭据提取适配（支持 `peInfo` 字段映射与可选独立端点 `api_paths.device_credentials`） | `internal/connector/controller/controller.go` + `internal/connector/controller/api_paths.go` + `internal/connector/controller/api_topology.go` + `internal/connector/controller/transform.go` | 修改 |
| 3 | `BastionRepository` 新增幂等同步写入方法 `UpsertSyncedCredential` 与 `BindSyncedDeviceCredential`（PG17 + 内存双实现） | `internal/repository/bastion_repo.go` | 修改 |
| 4 | `SyncService` 增加 `WithBastionCredentialSync` 选项与锁外凭据同步流程（含去重、脱敏与 `SyncResult` 统计字段） | `internal/service/sync_service.go` | 修改 |
| 5 | `cmd/server/main.go` 在 `bastionRepo` 与 32 字节 `BASTION_AES_KEY` 就绪时装配选项 | `cmd/server/main.go` | 修改 |

## 3. 数据库设计

本篇**无新增或修改数据表**，100% 复用 `spec_01`（`000022_device_ext_and_ssh_creds`）既有 `ssh_credentials` 与 `device_ext_attrs` 表：
- `ssh_credentials.created_by = 'controller_sync'` 用于标识由 `FullSync` 自动同步托管的凭据行，区分于运维手工创建的凭据；
- `device_ext_attrs.updated_by = 'controller_sync'` 用于标识由 `FullSync` 自动绑定的扩展记录，区分于运维通过 `PUT /api/v1/devices/:uid/ext` 或前端手工编辑的记录。

## 4. 冻结契约

### 4.1 导出符号（Go 接口、核心结构体与防偏移伪代码）

```go
// internal/connector/interface.go
// DeviceCredentialRecord 表示连接器采集到的单台设备 SSH 登录凭据。
// PlainSecret 为明文密码或私钥，严禁写入日志、Resource.Properties 或 GraphDB。
type DeviceCredentialRecord struct {
    DeviceUID      string // 设备标识（serial_number / hostname / device:<uid>，落库前统一 NormalizeDeviceUID）
    ConnectorName  string // 来源连接器名（如 "controller_prod"）
    SSHPort        int    // 默认 22（<=0 或 >65535 时回退 22）
    Username       string // 登录用户名（为空时跳过该条）
    AuthType       string // "PASSWORD" | "PRIVATE_KEY"，留空默认 "PASSWORD"
    PlainSecret    string // 明文密钥（为空时跳过该条）
    PrivilegeLevel string // "READ_ONLY" | "READ_WRITE"，留空默认 "READ_ONLY"
}

// DeviceCredentialFetcher 可选扩展接口：支持在全量同步期间提取设备 SSH 凭据的连接器。
// 与 DeviceConfigFetcher 一致，未实现的连接器在 FullSync 中自然跳过。
type DeviceCredentialFetcher interface {
    FetchDeviceCredentials(ctx context.Context) ([]DeviceCredentialRecord, error)
}
```

- **`repository.BastionRepository` 新增方法**（PG17 与 `memBastionRepo` 均须实现）：
  - `UpsertSyncedCredential(ctx context.Context, cred *SSHCredential) error`
  - `BindSyncedDeviceCredential(ctx context.Context, deviceUID string, credID int64) (bound bool, err error)`
- **`service.SyncService` 新增选项与结果字段**（`internal/service/sync_service.go`）：
  - `SyncResult` 新增可观测统计字段：`CredentialsSynced int`、`CredentialsSkippedManual int`
  - `service.WithBastionCredentialSync(repo repository.BastionRepository, aesKey []byte) SyncOption`
  - `service.WithCredentialSyncFunc(fn func() bool) SyncOption`（动态开关，默认 `true`，当 `repo == nil || len(aesKey) != 32` 时自动跳过）
- **锁外同步与按密钥指纹去重防偏移骨架**：

```go
// internal/service/sync_service.go
// 1) GraphLock 红线：FullSync 在 BulkCreate 与内存数据捕获完成后立即显式 s.lock.Unlock()（避免持写锁做外部 HTTP/AES/PG I/O），
//    再执行 s.syncDeviceCredentials(ctx)（失败仅记录 slog.Warn + SyncResult.Warnings，绝不导致 FullSync 失败）。
// 2) 凭据自动去重命名（避免 500 台同账号设备产生 500 条重复 ssh_credentials）：
//    fp := sha256.Sum256([]byte(fmt.Sprintf("%s|%s|%s|%d|%s|%s",
//        rec.ConnectorName, rec.Username, authType, port, privLevel, rec.PlainSecret)))
//    credName := fmt.Sprintf("sync:%s:%s:%s", rec.ConnectorName, rec.Username, hex.EncodeToString(fp[:6]))
//    // 若本次 FullSync 内存缓存 syncedCredIDs[credName] 已命中，直接复用 credID，避免重复 AES 加密与 DB UPSERT。
// 3) 加密与安全绑定：
//    enc, err := crypto.EncryptAESGCM(s.bastionAESKey, []byte(rec.PlainSecret))
//    cred := &repository.SSHCredential{
//        CredName: credName, SSHPort: port, Username: rec.Username, AuthType: authType,
//        EncryptedSecret: enc, PrivilegeLevel: privLevel, CreatedBy: "controller_sync",
//    }
//    if err := s.bastionRepo.UpsertSyncedCredential(ctx, cred); err != nil { ... }
//    bound, err := s.bastionRepo.BindSyncedDeviceCredential(ctx, rec.DeviceUID, cred.ID)
```

### 4.2 路由契约与 MCP 工具契约

- 本篇不新增 HTTP API 或 MCP 工具；现有 `POST /api/v1/sync/full` 与 MCP `sync_data` 自动触发凭据同步（当配置了有效 `bastion.aes_key` 且连接器实现 `DeviceCredentialFetcher` 时）；
- 同步生成的凭据可通过既有 `GET /api/v1/bastion/credentials` 查看（`encrypted_secret` 严格受 `json:"-"` 脱敏保护，仅返回 `has_secret: true` 与 `created_by: "controller_sync"`），并可被运维在页面或 `PUT /api/v1/devices/:uid/ext` 随时覆盖为自定义凭据。

### 4.3 错误语义

- 本篇不新增 HTTP 错误码；
- 连接器提取凭据失败、单条记录缺少 `DeviceUID`/`Username`/`PlainSecret`、AES 加密或 PG 写入失败时：
  - 记录结构化 `slog.Warn`（**日志字段严禁包含 `PlainSecret` 或 `EncryptedSecret`**）并追加 `assembler.ValidationWarning{Type: "credential_sync_error", Detail: ...}`；
  - 绝不阻断 `FullSync` 图同步主流程，保证既有无凭据控制器与 Mock 连接器 100% 向后兼容。

### 4.4 SQL 契约

- **`UpsertSyncedCredential`**（PG17 参数化 `$1..$7`）：
  - 仅在冲突行同样归属 `controller_sync` 时刷新密文与端口，绝不覆盖运维手工创建的同名凭据：
  ```sql
  INSERT INTO ssh_credentials
    (cred_name, ssh_port, username, auth_type, encrypted_secret, privilege_level, created_by)
  VALUES ($1, $2, $3, $4, $5, $6, 'controller_sync')
  ON CONFLICT (cred_name) DO UPDATE SET
    ssh_port         = CASE WHEN ssh_credentials.created_by = 'controller_sync' THEN EXCLUDED.ssh_port ELSE ssh_credentials.ssh_port END,
    username         = CASE WHEN ssh_credentials.created_by = 'controller_sync' THEN EXCLUDED.username ELSE ssh_credentials.username END,
    auth_type        = CASE WHEN ssh_credentials.created_by = 'controller_sync' THEN EXCLUDED.auth_type ELSE ssh_credentials.auth_type END,
    encrypted_secret = CASE WHEN ssh_credentials.created_by = 'controller_sync' THEN EXCLUDED.encrypted_secret ELSE ssh_credentials.encrypted_secret END,
    privilege_level  = CASE WHEN ssh_credentials.created_by = 'controller_sync' THEN EXCLUDED.privilege_level ELSE ssh_credentials.privilege_level END,
    updated_at       = CURRENT_TIMESTAMP(3)
  RETURNING id, created_at, updated_at;
  ```
- **`BindSyncedDeviceCredential`**（PG17 参数化 `$1, $2`，原子保护人工扩展属性）：
  - 若 `device_ext_attrs` 无记录：插入新行（`updated_by = 'controller_sync'`），返回 `bound = true`；
  - 若记录已存在且 `(ssh_credential_id IS NULL OR updated_by IN ('', 'controller_sync'))`：仅更新 `ssh_credential_id` 与 `updated_at`，**原样保留 `mgmt_ip_override`、`site_location`、`owner_team`、`custom_tags_jsonb`**，返回 `bound = true`；
  - 若记录已存在且已被运维手工绑定了凭据（`ssh_credential_id IS NOT NULL AND updated_by NOT IN ('', 'controller_sync')`）：不更新，返回 `bound = false, err = nil`。
  ```sql
  INSERT INTO device_ext_attrs (device_uid, ssh_credential_id, updated_by)
  VALUES ($1, $2, 'controller_sync')
  ON CONFLICT (device_uid) DO UPDATE SET
    ssh_credential_id = EXCLUDED.ssh_credential_id,
    updated_by        = CASE
                          WHEN device_ext_attrs.updated_by = '' THEN 'controller_sync'
                          ELSE device_ext_attrs.updated_by
                        END,
    updated_at        = CURRENT_TIMESTAMP(3)
  WHERE device_ext_attrs.ssh_credential_id IS NULL
     OR device_ext_attrs.updated_by IN ('', 'controller_sync')
  RETURNING device_uid;
  ```
  - 当 `QueryRow` 返回 `pgx.ErrNoRows` 时判定为命中人工保护规则，返回 `(false, nil)`（非错误）。

## 5. 行为语义

- **零侵入分离原则**：
  1. `ControllerConnector.collectDevices` 产出的 `connector.Resource.Properties` 严禁携带明文密码、私钥等敏感字段，图节点 `graph_nodes.props_jsonb` 中永不存任何 SSH 密钥；
  2. `ControllerConnector.FetchDeviceCredentials` 优先检查配置项 `api_paths.device_credentials`（若配置则调用独立凭据端点）；未配置时复用设备列表接口并按可配置 `credential_field_map`（默认兼容 `ssh-username`/`ssh_username`/`username`、`ssh-password`/`ssh_password`/`password`、`ssh-port`/`ssh_port`、`ssh-private-key`/`private_key`）提取凭据；控制器未返回凭据字段时返回空切片零报错；
- **运维手工配置绝对优先**：
  1. 若某设备已由运维在 `/api/v1/devices/:uid/ext` 绑定了专用只读凭据（`updated_by = "admin"` 等非 `controller_sync` 值），`FullSync` 自动跳过该设备绑定并递增 `SyncResult.CredentialsSkippedManual`，保护运维隔离策略；
  2. 若某设备由运维先填写了 `site_location` / `owner_team` / `mgmt_ip_override` 但尚未绑定凭据（`ssh_credential_id IS NULL`），`FullSync` 仅补齐 `ssh_credential_id`，绝不清空已填扩展字段；
- **并发与锁安全**：
  1. `FullSync` 的 `syncDeviceCredentials` 阶段在 `s.lock.Unlock()` 之后执行，不阻塞并发拓扑查询、爆炸半径分析与快照读取；
  2. 未配置 `BASTION_AES_KEY`（或长度非 32 字节）时，`SyncService` 静默跳过凭据同步并记录一次 `slog.Debug`，不破坏纯开发/测试环境的全量同步。

## 6. 任务清单（TDD 粒度）

- [ ] T1: 在 `internal/connector/interface.go` 定义 `DeviceCredentialRecord` 与 `DeviceCredentialFetcher`
- [ ] T2: 在 `internal/repository/bastion_repo.go` 实现 `UpsertSyncedCredential` 与 `BindSyncedDeviceCredential`（PG17 + `memBastionRepo`）及单测（覆盖手工绑定不被覆盖、已填扩展字段保留、仅 `ssh_credential_id` 为空时补齐）
- [ ] T3: 在 `internal/connector/controller/` 实现 `ControllerConnector.FetchDeviceCredentials` 及单测（覆盖 `peInfo` 内联凭据提取、独立端点覆盖、无凭据字段静默返回空、确认 `Collect("Device")` 零密文泄漏）
- [ ] T4: 改造 `internal/service/sync_service.go` 接入 `WithBastionCredentialSync`、锁外同步与同指纹凭据去重，并在 `cmd/server/main.go` 完成装配
- [ ] T5: 运行全量测试与静态检查（`gofmt` / `go vet` / `go test -race` / `golangci-lint`）

## 7. 文档同步

- [ ] `AGENTS.md` & `CLAUDE.md`：在 `SyncService` 与 `Bastion` 模块说明中补充 FullSync 可选凭据同步与人工覆盖保护语义
- [ ] `configs/connectors.yaml`：补充可选 `api_paths.device_credentials` 与 `credential_field_map` 示例注释
- [ ] `changelog/v5/spec/README.md`：`V1-1E` 勾选 `[x]`

## 8. 测试清单

| 测试点 | 落位 | 关键断言 |
|---|---|---|
| 10 台同账号密码设备去重落库为 1 条 `ssh_credentials` | `internal/service/sync_service_test.go` | `ListCredentials` 长度 == 1 且 `CreatedBy == "controller_sync"`；10 台设备均绑定至同一 `cred.ID`，密文可用 `DecryptAESGCM` 还原 |
| 运维手工绑定凭据在 `FullSync` 中零覆盖 | `internal/service/sync_service_test.go` + `internal/repository/bastion_repo_test.go` | 人工绑定 `credA` (`updated_by="ops"`) 后执行 `FullSync`，`ssh_credential_id` 仍为 `credA` 且 `CredentialsSkippedManual == 1` |
| 仅填机房/责任人未绑凭据时无损补齐 `ssh_credential_id` | `internal/repository/bastion_repo_test.go` | 补齐后 `ssh_credential_id` 生效且原 `site_location`/`owner_team`/`mgmt_ip_override`/`custom_tags` 100% 保留 |
| 控制器 `Collect("Device")` 严禁将明文密码写入图节点属性 | `internal/connector/controller/controller_test.go` | `peInfo` 含 `ssh-password` 时，图节点 `Properties` 不含任何密码字段，而 `FetchDeviceCredentials` 正确提取 |
| 未配置 `BASTION_AES_KEY` 或连接器未实现接口时平滑跳过 | `internal/service/sync_service_test.go` | `FullSync` 返回 `err == nil`，图同步结果正常且零 panic |

## 9. 验收门

- [ ] `gofmt -l .` 零输出，`go vet ./...` 零告警
- [ ] `go build ./... && go test -race ./internal/connector/... ./internal/repository/... ./internal/service/...` 全绿
- [ ] `PATH="$(go env GOPATH)/bin:$PATH" golangci-lint run --timeout=5m` 零新增告警
- [ ] §2 交付物逐项核对无遗漏，新增核心逻辑覆盖率 `≥ 80%`
- [ ] 确认任何日志、图节点 `props_jsonb`、REST API 响应均零明文密码泄漏
- [ ] 严禁引入任何 GPL / AGPL 协议代码或依赖

## 10. 可提交节点

- 建议 commit：`feat(sync): sync device SSH credentials into bastion store during FullSync（spec 04b，PR V1-1E）`
