# Feature Specification: 受控 SSH 网关增强 — FullSync 自动同步控制器设备 SSH 凭据与无侵入分离接入

**Feature Branch**: `010-p2-spec04b-fullsync-cred-sync`  
**Created**: 2026-12-16  
**Status**: Draft  
**Source PR Spec**: [P2_spec_04b_fullsync_device_credential_sync.md](../../changelog/v5/spec/v1/P2_spec_04b_fullsync_device_credential_sync.md) (`V1-1E`)

## User Scenarios & Testing *(mandatory)*

### User Story 1 - 全量同步自动纳管控制器设备 SSH 凭据并按指纹去重 (Priority: P1)

在已对接 SDN 控制器且控制器托管设备登录凭据的场景下，运维触发 `FullSync`（REST / MCP / 定时任务）后，系统自动从实现 `DeviceCredentialFetcher` 的连接器提取设备凭据，经 AES-256-GCM 加密后按同账号/密码指纹去重写入 `ssh_credentials`（`created_by = 'controller_sync'`），并自动绑定至 `device_ext_attrs`，避免逐台手工录入。

**Independent Test**: 10 台同账号密码设备在 `SyncService.FullSync` 后仅生成 1 条 `ssh_credentials` 记录且 10 台设备均绑定至同一 `cred.ID`，密文可通过 `crypto.DecryptAESGCM` 还原，图节点与日志零明文泄漏。

**Acceptance Scenarios**:

1. **Given** 控制器返回的 10 台设备共享同一组 SSH 用户名与密码，**When** 执行 `SyncService.FullSync`，**Then** 仅写入 1 条 `created_by='controller_sync'` 的加密 `ssh_credentials`，10 台设备均自动绑定至该 `cred.ID`，`SyncResult.CredentialsSynced == 10`。
2. **Given** 控制器设备接口响应中包含 `ssh-password`/`ssh-private-key`，**When** 执行 `ControllerConnector.Collect("Device")` 与 `FetchDeviceCredentials`，**Then** `Device` 图节点 `Properties` 严禁包含任何明文密钥字段，而 `FetchDeviceCredentials` 准确提取对应记录。

---

### User Story 2 - 运维手工配置绝对优先与扩展字段无损保护 (Priority: P1)

运维通过 `/api/v1/devices/:uid/ext` 或 `/bastion` 为设备手工绑定专用只读凭据、或预先填写了机房/责任人/管理 IP 覆盖等扩展属性时，`FullSync` 绝不覆盖运维手工绑定的凭据，也不会清空已填写的扩展属性。

**Independent Test**: 单测在 PG SQL Mock 与内存仓储及 `SyncService` 端到端场景下验证手工绑定零覆盖与空凭据槽位无损补齐。

**Acceptance Scenarios**:

1. **Given** 设备已被运维手工绑定凭据 `credA`（`updated_by = "ops"`），**When** `FullSync` 同步控制器凭据，**Then** `device_ext_attrs.ssh_credential_id` 保持为 `credA`，`SyncResult.CredentialsSkippedManual == 1`。
2. **Given** 设备由运维预填了 `site_location`/`owner_team`/`mgmt_ip_override`/`custom_tags` 但 `ssh_credential_id IS NULL`，**When** `FullSync` 同步凭据，**Then** 仅补齐 `ssh_credential_id`，所有已填扩展字段 100% 原样保留。

---

### User Story 3 - 锁外容错执行与零侵入向后兼容 (Priority: P2)

凭据同步在 `FullSync` 释放 `GraphLock` 写锁之后执行，不阻塞并发拓扑查询与爆炸半径分析；当未配置 32 字节 `BASTION_AES_KEY`、连接器未实现 `DeviceCredentialFetcher` 或控制器未返回凭据字段时平滑跳过，绝不阻断图同步主流程。

**Independent Test**: 未配置有效密钥或连接器返回错误/未实现接口时，`FullSync` 正常完成图同步且记录脱敏 Warning，并发读锁不被持锁阻塞。

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: 在 `internal/connector/interface.go` 定义 `DeviceCredentialRecord` 与可选接口 `DeviceCredentialFetcher`（不修改 `Connector` 主接口）。
- **FR-002**: `ControllerConnector` 实现 `DeviceCredentialFetcher`，支持可选独立端点 `api_paths.device_credentials` 与可配置 `credential_field_map`（默认兼容 `ssh-username`/`ssh_username`/`username`、`ssh-password`/`ssh_password`/`password`、`ssh-port`/`ssh_port`、`ssh-private-key`/`private_key`），严禁将任何密码/私钥写入 `Resource.Properties` 或日志。
- **FR-003**: `repository.BastionRepository` 新增 `UpsertSyncedCredential` 与 `BindSyncedDeviceCredential`（PG17 参数化 SQL + `memBastionRepo` 双实现），严格保护手工创建凭据与手工绑定/扩展字段。
- **FR-004**: `SyncService` 新增 `WithBastionCredentialSync`、`WithCredentialSyncFunc` 选项及 `SyncResult.{CredentialsSynced, CredentialsSkippedManual}` 字段；在 `FullSync` 释放 `GraphLock` 后执行凭据同步、按密钥 SHA-256 指纹去重并使用内存缓存避免重复加密与 DB UPSERT，错误仅记脱敏 `slog.Warn` + `ValidationWarning` 不阻断主流程。
- **FR-005**: `cmd/server/main.go` 调整 `bastionRepo` 初始化顺序至 `SyncService` 之前，并在 `bastionRepo` 与 32 字节 `BASTION_AES_KEY` 就绪时自动装配 `WithBastionCredentialSync`。

### Non-Goals (Out of Scope)

- 不新增 PostgreSQL 数据表或迁移脚本，不修改前端页面，不包含控制器侧密码反向写回。

## Success Criteria *(mandatory)*

- **SC-001**: `gofmt -l .` 零输出、`go vet ./...`、`go build ./...`、`go test -race ./...` 与 `golangci-lint run --new-from-rev=main --timeout=5m` 全绿。
- **SC-002**: 新增核心逻辑覆盖率 `≥ 80%`，覆盖 Spec §8 全部 5 项测试点。
- **SC-003**: 日志、图节点属性与 REST API 响应零明文密码泄漏；零新增第三方依赖，零 GPL/AGPL。
