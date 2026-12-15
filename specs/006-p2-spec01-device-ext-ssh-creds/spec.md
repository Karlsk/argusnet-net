# Feature Specification: Bastion & CMDB 扩展 — 设备人工扩展属性与 AES 加密 SSH 凭据管理

**Feature Branch**: `006-p2-spec01-device-ext-ssh-creds`  
**Created**: 2026-12-14  
**Status**: Draft  
**Source PR Spec**: [P2_spec_01_device_ext_and_ssh_credentials.md](../../changelog/v5/spec/v1/P2_spec_01_device_ext_and_ssh_credentials.md) (`V1-1A`, Wave 2 首篇)  
**Prerequisites**: `P2_spec_07` (`V1-2C`, merged on `main`) & `P2_spec_05` (`000021`, merged on `main`)

---

## User Scenarios & Testing *(mandatory)*

### User Story 1 - AES-256-GCM 凭据加密与全局设备 UID 规范化叶子包 (Priority: P1)

作为平台开发者与安全架构师，我希望拥有无内部业务依赖的叶子工具包 `pkg/crypto`（AES-256-GCM 随机 Nonce 加解密）与 `pkg/utils.NormalizeDeviceUID`（统一剥离首尾空白与 `device:` 前缀），使 `internal/repository`、`internal/bastion`、`internal/service` 与 `internal/api/handlers` 都能安全单向导入而不产生循环依赖，且全平台对 `device_uid` 的标识处理彻底消除带/不带 `device:` 前缀的歧义。

**Why this priority**: 所有凭据落盘加密与设备扩展属性主键归一化均依赖这两项基础原子能力，是防止循环依赖与密钥安全红线的最底层基石。

**Independent Test**: 直接运行 `go test -race -cover ./pkg/crypto/... ./pkg/utils/...` 验证随机 Nonce、防篡改、非法密钥长度校验与 `NormalizeDeviceUID` 边界用例。

**Acceptance Scenarios**:

1. **Given** 一个 32 字节 AES-256 密钥与同一明文密码，**When** 连续两次调用 `crypto.EncryptAESGCM`，**Then** 两次生成的 `base64(nonce|ciphertext)` 密文不相同，且均可经 `crypto.DecryptAESGCM` 准确还原原始明文。
2. **Given** 合法密文被篡改任意字节或截断，或传入非 32 字节密钥，**When** 调用加解密函数，**Then** 立即返回明确错误而不返回伪明文。
3. **Given** 输入 `"device:NJ-SCT-R01"`、`"  device:NJ-SCT-R01  "`、`"NJ-SCT-R01"`、`""`，**When** 调用 `utils.NormalizeDeviceUID`，**Then** 分别返回 `"NJ-SCT-R01"`、`"NJ-SCT-R01"`、`"NJ-SCT-R01"`、`""`。

---

### User Story 2 - SSH 凭据安全管理 CRUD 与强制脱敏 (Priority: P1)

作为网络运维管理员，我希望通过 REST API（`/api/v1/bastion/credentials`）创建、查询、更新和删除 SSH 登录凭据（支持 `PASSWORD` / `PRIVATE_KEY` 与 `READ_ONLY` / `READ_WRITE` 权限分级），所有密钥均经 AES-256-GCM 加密后持久化到 PostgreSQL 17（支持无 PG 时降级内存仓储），任何 GET/LIST 响应与日志绝不暴露明文或密文，仅返回 `has_secret: true`；更新时留空 `secret` 保留原密文；删除已被设备绑定的凭据时默认受保护拦截（返回 `400062`），仅在显式传 `force=true` 时允许强制删除并自动置空关联设备外键。

**Why this priority**: 为后续 `spec_02`（AI 只读 SSH 池）和 `spec_04`（WebSSH 终端）提供受保护的凭据中心，必须严格落实脱敏铁律与防误删保护。

**Independent Test**: 使用内存仓储 + Gin 测试引擎调用全部 4 个凭据端点，断言响应 JSON 零明文/零密文泄漏、空 `secret` 更新保留原密文、绑定设备未传 `force=true` 返回 HTTP 400 + `400062`、`force=true` 删除成功并将设备 `ssh_credential_id` 置 `nil`、非法端口/枚举返回 HTTP 400 + `400001`、未配置有效 32 字节 `BASTION_AES_KEY` 拒绝写入。

**Acceptance Scenarios**:

1. **Given** 已配置 32 字节 `bastion.aes_key`（支持 `BASTION_AES_KEY` 覆盖），**When** 携带明文密码调用 `POST /api/v1/bastion/credentials`，**Then** 返回 HTTP 201，底层仓储仅存 AES-256-GCM 密文，响应 JSON 不含 `secret`/`encrypted_secret` 字段且含 `has_secret: true`，操作人 `created_by` 来自 JWT/API Key 上下文（缺省 `"system"`）。
2. **Given** 已存在的凭据记录，**When** 调用 `PUT /api/v1/bastion/credentials/:id` 且 `secret == ""`，**Then** 仅更新端口/用户名/权限级别等元数据，保留原 `encrypted_secret` 不变；当传入新 `secret` 时重新加密覆盖。
3. **Given** 某凭据已被至少 1 台设备的 `device_ext_attrs.ssh_credential_id` 引用，**When** 调用 `DELETE /api/v1/bastion/credentials/:id` 且未传 `force=true`，**Then** 返回 HTTP 400 与业务错误码 `400062`（`CodeBastionCredentialInUse`）；**When** 传入 `?force=true`，**Then** 删除成功并将引用设备的 `ssh_credential_id` 置空（对应 PG `ON DELETE SET NULL`）。
4. **Given** 服务未配置合法 32 字节 `bastion.aes_key`，**When** 调用创建凭据或带新 `secret` 更新凭据，**Then** 拒绝写入并返回明确错误，同时启动时输出 `slog.Warn` 告警。
5. **Given** 传入端口 `0` 或 `70000`、或非法 `auth_type` / `privilege_level`，**When** 调用创建/更新凭据接口，**Then** 返回 HTTP 400 与 `400001`（`CodeBadRequest`）。

---

### User Story 3 - 设备人工扩展属性独立持久化与拓扑左联合入 (Priority: P1)

作为网络运维人员，我希望通过 `GET/PUT /api/v1/devices/:uid/ext` 为设备维护独立于控制器同步的扩展属性（`ssh_credential_id`、`mgmt_ip_override`、`site_location`、`owner_team`、`custom_tags_jsonb`），并在执行控制器 `FullSync` 重建拓扑后，调用 `AnalysisService.QueryTopologyPaged(..., "Device", ...)` 时自动左联合入 `_ext` 字段，且即使扩展属性仓储故障也仅记录告警而不阻断拓扑主查询。

**Why this priority**: 解决 SDN 控制器全量同步覆盖手工台账的痛点，并保证与现有拓扑查询零破坏融合。

**Independent Test**: 在 `PGMemoryGraph` + `MemBastionRepository` 上写入设备扩展属性，执行图清空+重建（模拟 `FullSync`），随后调用 `AnalysisService.QueryTopologyPaged` 断言每台设备仍准确携带 `_ext` 属性，且仓储返回错误时拓扑节点仍正常返回并记录降级。

**Acceptance Scenarios**:

1. **Given** 调用方通过 `PUT /api/v1/devices/device:NJ-SCT-R01/ext` 或 `PUT /api/v1/devices/NJ-SCT-R01/ext` 写入扩展属性，**When** 通过任意带或不带 `device:` 前缀的 UID 查询 `GET /api/v1/devices/:uid/ext`，**Then** 均命中同一条 `device_uid = "NJ-SCT-R01"` 记录，且 `custom_tags` 永不为 `null`（缺省为 `{}`）。
2. **Given** 设备 `NJ-SCT-R01` 已在 `device_ext_attrs` 维护机房、责任人与凭据绑定，**When** 控制器执行全量同步清空重建图库节点后再调用 `AnalysisService.QueryTopologyPaged(ctx, "default", "Device", 20, 0)`，**Then** 返回的设备节点 map 中自动包含 `_ext` 字段并保留完整人工扩展信息（UID 提取优先 `serial_number`，其次 `utils.NormalizeDeviceUID(uri)`）。
3. **Given** `BatchGetDeviceExtAttrs` 返回数据库错误，**When** 调用 `AnalysisService.QueryTopologyPaged(ctx, "default", "Device", 20, 0)`，**Then** 仅记录 `slog.Warn`，不返回错误，拓扑节点数据完整返回。
4. **Given** 查询非 `Device` 标签（如 `Interface`、`Link`），**When** 调用 `AnalysisService.QueryTopologyPaged`，**Then** 不触发 `BatchGetDeviceExtAttrs` 调用。

---

### Edge Cases

- `pkg/crypto`：密钥长度 ≠ 32 字节（0、16、24、31、33 字节）→ 报错；空明文加密/解密 → 支持或正常往返；非法 Base64、密文短于 Nonce 长度（12 字节）、GCM Tag 校验失败 → 均返回错误。
- `pkg/utils.NormalizeDeviceUID`：含前后空格（`"  device:R1  "` → `"R1"`）、仅 `"device:"` → `""`、空字符串 → `""`、无前缀 `"R1"` → `"R1"`。
- 凭据名称唯一性冲突（`cred_name UNIQUE`）：重复创建或更新为已存在名称 → 返回 HTTP 400/409 明确业务错误（不泄露 SQL 内部细节）。
- 凭据 ID 非法（非数字或 `<= 0`）→ 返回 HTTP 400（`400001`）；凭据不存在 → 返回 HTTP 404（`404061` `CodeBastionCredentialNotFound`）。
- `GET /api/v1/devices/:uid/ext` 查询尚未配置扩展属性的设备：返回默认空扩展对象（含规范化后的 `device_uid`、`custom_tags: {}`）或明确结构（参考 `TopologyLayoutRepository`：未记录时返回空默认结构而非 500，便于前端表单直接回显与保存）。
- `PUT /api/v1/devices/:uid/ext` 指定不存在的 `ssh_credential_id`：校验并返回 `404061`（`CodeBastionCredentialNotFound`），避免外键违规直接报 500。
- `PUT /api/v1/devices/:uid/ext` 传入 `custom_tags: nil`：仓储层和出口统一归一化为 `{}`（非 `null`）。
- 路由共存：Gin 同时注册 `/devices/config/latest` 与 `/devices/:uid/ext` 必须无路由冲突 panic。
- `AnalysisService` 未调用 `WithAnalysisBastionRepo`（即 `bastionRepo == nil`）：完全保持现有行为，不附带 `_ext`，零破坏向后兼容。

---

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001（PG17 迁移脚本 `000022`）**: MUST 新增成对可逆迁移脚本 `internal/repository/migrations/000022_device_ext_and_ssh_creds.{up,down}.sql`，建表 `ssh_credentials` 与 `device_ext_attrs`，包含全部冻结列、默认值（`TIMESTAMPTZ(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3)`、`JSONB NOT NULL DEFAULT '{}'::jsonb`）、外键 `ON DELETE SET NULL` 及索引 `idx_dev_ext_cred` 与 `idx_dev_ext_tags_gin`。
- **FR-002（无内部依赖叶子包）**: MUST 新增 `pkg/crypto/aes.go`（导出 `EncryptAESGCM`、`DecryptAESGCM`，AES-256-GCM + `crypto/rand` 随机 12B Nonce + `base64(nonce|ciphertext)`，严格校验 32 字节密钥）并在 `pkg/utils/uri.go` 补充 `NormalizeDeviceUID(raw string) string`；两个包严禁导入 `internal/*`。
- **FR-003（Bastion 仓储层）**: MUST 新增 `internal/repository/bastion_repo.go`，定义领域结构体 `SSHCredential`（`EncryptedSecret` 标注 `json:"-"`，`HasSecret bool` 标注 `json:"has_secret"`）、`DeviceExtAttr`（`CustomTags map[string]any` 出口永不为 `nil`）、哨兵错误 `ErrBastionCredentialNotFound` / `ErrBastionCredentialInUse` / `ErrBastionCredentialDuplicate`、接口 `BastionRepository`（8 个核心方法：`CreateCredential`、`UpdateCredential`、`DeleteCredential`、`GetCredential`、`ListCredentials`、`UpsertDeviceExtAttr`、`GetDeviceExtAttr`、`BatchGetDeviceExtAttrs`），并提供 PostgreSQL (`NewPGBastionRepository`) 与内存 (`NewMemBastionRepository`) 双实现；所有入口自动经 `utils.NormalizeDeviceUID` 归一化 `device_uid`；`UpdateCredential` 当 `EncryptedSecret == ""` 时不覆盖数据库原密文列；`DeleteCredential` 支持 `force bool`（未传 `force` 且有设备引用时返回 `ErrBastionCredentialInUse`）。
- **FR-004（统一配置与环境覆盖）**: MUST 在 `internal/config/config.go` 新增冻结的 `BastionConfig` 结构体并挂载到 `Config.Bastion`，在 `Load` 设置合理默认值并在 `applyEnvOverrides` 显式绑定 `BASTION_AES_KEY`，同步更新 `configs/config.yaml`。
- **FR-005（错误码 `MM=06`）**: MUST 在 `internal/api/response/response.go` 更新错误码注释（含 `403`/`409` 与 `MM=06~08`）并新增 `MM=06` Bastion 模块错误码 `CodeBastionCredentialNotFound (404061)` 与 `CodeBastionCredentialInUse (400062)`。
- **FR-006（Handler、鉴权提取与路由）**: MUST 新增 `internal/api/handlers/auth_helper.go`（`currentUsername(c *gin.Context) string`）与 `internal/api/handlers/device_ext.go`（实现 6 个 REST 端点，含 Swagger 注解、端口 `1~65535` 与枚举校验、AES 密钥长度校验、强制脱敏、`force=true` 参数处理），并在 `internal/api/server.go` 的 `HandlerDeps` 注入 `BastionRepo` 与 `BastionConfig` 注册 6 条路由。
- **FR-007（拓扑设备左联合入 `_ext` 与主入口装配）**: MUST 在 `internal/service/analysis_service.go` 新增 `WithAnalysisBastionRepo(repo repository.BastionRepository)`，在 `QueryTopologyPaged` 查询 `label == "Device"` 且 `bastionRepo != nil` 时批量调用 `BatchGetDeviceExtAttrs`（UID 优先取 `serial_number`，其次 `utils.NormalizeDeviceUID(uri)`）将匹配记录注入 `props["_ext"]`，查询失败仅 `slog.Warn` 降级继续返回拓扑；在 `cmd/server/main.go` 初始化 `bastionRepo`（PG 优先、内存降级），启动时校验 `cfg.Bastion.AESKey` 长度（非 32 字节输出 `slog.Warn`），并同时注入 `AnalysisService` 与 `HandlerDeps`。
- **FR-008（文档与看板同步）**: MUST 同步更新 `AGENTS.md` 与 `CLAUDE.md`（保持逐字节一致，目录地图增加 `pkg/crypto/` 与 `bastion_repo.go`）并在 `changelog/v5/spec/README.md` 将 `V1-1A` 勾选 `[x]`。
- **FR-009（合规与边界）**: 严禁引入任何新第三方依赖（尤其严禁 GPL/AGPL）；不实现 SSH 建连/执行（留给 `spec_02`）与手动新增设备（留给 `spec_16`）。

### Key Entities *(include if feature involves data)*

- **`SSHCredential` (`ssh_credentials`)**:
  - `ID int64` (`json:"id"`)
  - `CredName string` (`json:"cred_name"`)
  - `SSHPort int` (`json:"ssh_port"`)
  - `Username string` (`json:"username"`)
  - `AuthType string` (`json:"auth_type"` — `PASSWORD` | `PRIVATE_KEY`)
  - `EncryptedSecret string` (`json:"-"` — 严禁序列化出口)
  - `HasSecret bool` (`json:"has_secret"`)
  - `PrivilegeLevel string` (`json:"privilege_level"` — `READ_ONLY` | `READ_WRITE`)
  - `CreatedBy string` (`json:"created_by"`)
  - `CreatedAt time.Time` (`json:"created_at"`)
  - `UpdatedAt time.Time` (`json:"updated_at"`)
- **`DeviceExtAttr` (`device_ext_attrs`)**:
  - `DeviceUID string` (`json:"device_uid"` — 去前缀 `serial_number`)
  - `SSHCredentialID *int64` (`json:"ssh_credential_id,omitempty"`)
  - `MgmtIPOverride string` (`json:"mgmt_ip_override"`)
  - `SiteLocation string` (`json:"site_location"`)
  - `OwnerTeam string` (`json:"owner_team"`)
  - `CustomTags map[string]any` (`json:"custom_tags"` — 永不为 `null`，默认 `{}`)
  - `UpdatedBy string` (`json:"updated_by"`)
  - `CreatedAt time.Time` (`json:"created_at"`)
  - `UpdatedAt time.Time` (`json:"updated_at"`)

---

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: `pkg/crypto`、`pkg/utils`、`internal/repository`、`internal/api/handlers`、`internal/api/response`、`internal/config`、`internal/service` 全部通过 `go vet`、`go build` 与 `go test -race`。
- **SC-002**: `pkg/crypto`、新增 `device_ext.go`/`auth_helper.go` Handler、新增 `bastion_repo.go` 单测覆盖率均 `≥ 80%`，且修改包总体覆盖率均不低于基线。
- **SC-003**: 凭据 GET/LIST/POST/PUT 所有响应 JSON 断言不含明文密码/私钥及 `encrypted_secret` 字段，仅输出 `has_secret: true`。
- **SC-004**: `000022_device_ext_and_ssh_creds.{up,down}.sql` 成对语法与可逆性完备（若无本地 Docker/PG，则通过 SQL 静态核查并列明容器迁移补验项）。
- **SC-005**: `golangci-lint run --new-from-rev=main --timeout=5m` 零新增告警；`gofmt -l .` 为空；`diff -q AGENTS.md CLAUDE.md` 无差异；`git diff go.mod go.sum` 为空。
