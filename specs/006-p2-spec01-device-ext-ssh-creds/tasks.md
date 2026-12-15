# Tasks: Bastion & CMDB 扩展 — 设备人工扩展属性与 AES 加密 SSH 凭据管理

**Input**: Design documents from `/specs/006-p2-spec01-device-ext-ssh-creds/`  
**Prerequisites**: [plan.md](./plan.md), [spec.md](./spec.md), [research.md](./research.md), [data-model.md](./data-model.md), [contracts/bastion-cred-ext-contract.md](./contracts/bastion-cred-ext-contract.md)  
**Source PR Spec**: [P2_spec_01_device_ext_and_ssh_credentials.md](../../changelog/v5/spec/v1/P2_spec_01_device_ext_and_ssh_credentials.md) (`V1-1A`)

**Tests**: 本 PR 严格遵循 TDD（红→绿→重构），先编写叶子包、仓储、Handler 与 Service 集成单测，再编写实现使其转绿。

---

## Phase 1: Foundation — PG17 迁移脚本与零内部依赖叶子包 (Priority: P1) 🎯 MVP

**Goal**: 落地 `000022` 成对可逆迁移脚本，以及无内部依赖的 `pkg/crypto` 与 `pkg/utils.NormalizeDeviceUID`。

**Independent Test**: `go test -race -cover ./pkg/crypto/... ./pkg/utils/...`

- [X] T001 [P] 新增可逆迁移脚本 `internal/repository/migrations/000022_device_ext_and_ssh_creds.up.sql` 与 `.down.sql`（对应原 Spec T1）：
  - `ssh_credentials` 表（`id`、`cred_name UNIQUE`、`ssh_port DEFAULT 22`、`username`、`auth_type DEFAULT 'PASSWORD'`、`encrypted_secret`、`privilege_level DEFAULT 'READ_ONLY'`、`created_by`、`created_at/updated_at TIMESTAMPTZ(3)`）；
  - `device_ext_attrs` 表（`device_uid PK`、`ssh_credential_id BIGINT REFERENCES ssh_credentials(id) ON DELETE SET NULL`、`mgmt_ip_override`、`site_location`、`owner_team`、`custom_tags_jsonb JSONB NOT NULL DEFAULT '{}'::jsonb`、`updated_by`、`created_at/updated_at TIMESTAMPTZ(3)`）；
  - 索引 `idx_dev_ext_cred` 与 `idx_dev_ext_tags_gin USING GIN (custom_tags_jsonb)`；`.down.sql` 按依赖逆序删除。
- [X] T002 [P] [US1] 编写 `pkg/crypto/aes_test.go` 与补充 `pkg/utils/uri_test.go`（TDD RED）：
  - 覆盖随机 Nonce（同明文两次加密密文不同）、加解密往返、任意字节篡改/截断/非法 Base64 报错、非 32 字节密钥报错；
  - 覆盖 `NormalizeDeviceUID`（带/不带 `device:` 前缀、首尾空格、空串、仅 `"device:"`）。
- [X] T003 [US1] 实现 `pkg/crypto/aes.go`（`EncryptAESGCM`、`DecryptAESGCM`）与更新 `pkg/utils/uri.go`（`NormalizeDeviceUID`），使 T002 转绿且覆盖率 ≥ 90%。

---

## Phase 2: Config & Repository — `BastionConfig` 与 `BastionRepository` 双实现 (Priority: P1) 🎯 MVP

**Goal**: 落地统一 `BastionConfig` 与 PG17 + 内存双实现 `BastionRepository`，保障并发安全、空密钥保留、防误删与 `custom_tags` 永不为 `null`。

**Independent Test**: `go test -race -cover ./internal/config/... ./internal/repository/...`

- [X] T004 [US2] 扩展 `internal/config/config.go`、`configs/config.yaml` 与 `internal/config/config_test.go`：
  - 新增冻结的 `BastionConfig`（8 字段及默认值），在 `applyEnvOverrides` 显式绑定 `BASTION_AES_KEY`；
  - 在 `configs/config.yaml` 增加 `bastion` 配置节；
  - 单测验证默认值加载与 `BASTION_AES_KEY` 环境变量覆盖。
- [X] T005 [US2] 编写 `internal/repository/bastion_repo_test.go`（TDD RED，对应原 Spec T2）：
  - 覆盖内存实现全 8 方法（CRUD、名称唯一冲突、空 `EncryptedSecret` 更新保留原密文、`DeleteCredential(force=false)` 绑定保护返回 `ErrBastionCredentialInUse`、`force=true` 自动置空关联设备 `SSHCredentialID`、UID 自动归一化、`CustomTags` nil→`{}`、并发 `-race` 读写与副本隔离）；
  - 使用既有 `pgMockQuerier` 覆盖 PG17 实现的 SQL 参数化、行扫描、`ON CONFLICT DO UPDATE`、空密文分支、`ANY($1)` 批量查询与 `pgx.ErrNoRows`/唯一键冲突映射。
- [X] T006 [US2] 实现 `internal/repository/bastion_repo.go`（对应原 Spec T2）：
  - 定义 `SSHCredential`（`EncryptedSecret` `json:"-"`，`HasSecret` `json:"has_secret"`）、`DeviceExtAttr`、`BastionRepository` 接口及哨兵错误；
  - 实现 `NewPGBastionRepository(pool *pgxpool.Pool)` 与 `NewMemBastionRepository()`，使 T005 转绿。

---

## Phase 3: HTTP API — 错误码 `MM=06`、鉴权提取、Handler 与路由注册 (Priority: P1)

**Goal**: 暴露 6 个受鉴权保护、强制脱敏的 Bastion 凭据与设备扩展属性 REST 端点。

**Independent Test**: `go test -race -cover ./internal/api/response/... ./internal/api/handlers/...`

- [X] T007 [US2] 更新 `internal/api/response/response.go`（对应原 Spec T3）：
  - 更新顶部注释补充 `403`/`409` 与 `MM=06~08`；
  - 新增 `CodeBastionCredentialNotFound (404061)` 与 `CodeBastionCredentialInUse (400062)`。
- [X] T008 [US2] 编写 `internal/api/handlers/device_ext_test.go`（TDD RED，对应原 Spec T3）：
  - 覆盖 `currentUsername`（有 JWT claims / API Key claims / 无上下文回退 `"system"`）；
  - 覆盖 `POST/GET/PUT/DELETE /api/v1/bastion/credentials`：201 创建、LIST/GET/POST/PUT 响应体全量字符串断言不含明文密码/私钥及 `encrypted_secret` 仅含 `has_secret: true`、空 `secret` 更新保留原密文、非空 `secret` 更新重新加密、未配置 32 字节密钥拒绝写入、端口越界/非法 `auth_type`/`privilege_level` 返回 `400`+`400001`、绑定设备未传 `force=true` 返回 `400`+`400062`、传 `force=true` 成功删除、不存在 ID 返回 `404`+`404061`；
  - 覆盖 `GET/PUT /api/v1/devices/:uid/ext`：带/不带 `device:` 前缀归一、不存在 `ssh_credential_id` 返回 `404`+`404061`、`custom_tags` 默认 `{}` 非 `null`、与 `/devices/config/latest` 同路由组共存无 Gin 冲突。
- [X] T009 [US2] 实现 `internal/api/handlers/auth_helper.go`、`internal/api/handlers/device_ext.go`（含完整 Swagger 注解）并在 `internal/api/server.go` 的 `HandlerDeps` 增加 `BastionRepo` / `BastionConfig` 注册 6 条路由，使 T008 转绿且新增 Handler 覆盖率 ≥ 80%。

---

## Phase 4: Service & Main Wiring — 拓扑 `_ext` 自动左联合入与主入口装配 (Priority: P1)

**Goal**: `FullSync` 重建拓扑后，查询设备拓扑仍自动合入 PG17 人工扩展属性，且仓储异常优雅降级不阻断主查询。

**Independent Test**: `go test -race -cover ./internal/service/...`

- [X] T010 [US3] 补充 `internal/service/analysis_service_test.go`（TDD RED，对应原 Spec T4）：
  - 使用 `PGMemoryGraph` + `NewMemBastionRepository()` 写入设备扩展属性，模拟控制器 `FullSync`（`ClearDB` + `BulkCreate`）后调用 `QueryTopologyPaged(..., "Device", ...)`，断言 `_ext` 完整保留（覆盖 `serial_number` 优先与 `NormalizeDeviceUID(uri)` 兜底）；
  - 覆盖查询非 `Device` 标签不触发批量查询；
  - 覆盖 `BatchGetDeviceExtAttrs` 返回错误时仅降级告警、拓扑结果正常返回。
- [X] T011 [US3] 更新 `internal/service/analysis_service.go` 与 `cmd/server/main.go`（对应原 Spec T4）：
  - `AnalysisService` 新增 `bastionRepo repository.BastionRepository` 与 `WithAnalysisBastionRepo(repo)`；
  - `QueryTopologyPaged` 释放 `GraphLock` 读锁后，当 `label == "Device" && s.bastionRepo != nil` 时批量调用 `BatchGetDeviceExtAttrs` 注入 `props["_ext"]`，失败仅 `slog.Warn` 降级；
  - `cmd/server/main.go` 初始化 `bastionRepo`（PG 优先、内存降级），启动校验 `len(cfg.Bastion.AESKey) != 32` 时输出 `slog.Warn`（严禁打印密钥内容），并注入 `AnalysisService` 与 `api.HandlerDeps`。

---

## Phase 5: Docs Sync, Convergence & Acceptance Gates (Priority: P2)

- [X] T012 [P] 同步文档（对应原 Spec §7）：
  - 更新 `AGENTS.md` 与 `CLAUDE.md`（逐字节一致）：在目录地图中增加 `pkg/crypto/` 与 `internal/repository/bastion_repo.go`；
  - 更新 `changelog/v5/spec/README.md`：`V1-1A`（篇号 01）状态由 `[ ]` 更新为 `[x]`。
- [X] T013 运行全量静态检查与竞态测试（对应原 Spec T5 & §9）：
  - `gofmt -l .`、`diff -q AGENTS.md CLAUDE.md`、`git diff go.mod go.sum`；
  - 非 `webfs` 全仓 `go vet`、`go build`、`go test -race -short`；
  - `pkg/crypto`、`pkg/utils`、`internal/repository`、`internal/api/handlers`、`internal/service` 覆盖率核查（新增/修改代码 `≥ 80%` 且不低于基线）；
  - `golangci-lint run --new-from-rev=main --timeout=5m` 零新增告警；
  - 凭据响应零密钥泄漏核验与 `000022` SQL 可逆性静态复核，输出 Spec 级验收报告。

---

## Dependencies & Execution Order

- **Phase 1 (T001, T002 → T003)** → **Phase 2 (T004, T005 → T006)** → **Phase 3 (T007 → T008 → T009)** → **Phase 4 (T010 → T011)** → **Phase 5 (T012 → T013)**
- T002/T005/T008/T010 严格先于对应实现 T003/T006/T009/T011（TDD 红→绿）。
