# Tasks: 受控 SSH 网关增强 — FullSync 自动同步控制器设备 SSH 凭据与无侵入分离接入

**Input**: Design documents from `/specs/010-p2-spec04b-fullsync-cred-sync/`  
**Prerequisites**: [plan.md](./plan.md), [spec.md](./spec.md), [research.md](./research.md), [data-model.md](./data-model.md), [contracts/credential-sync-contract.md](./contracts/credential-sync-contract.md)  
**Source PR Spec**: [P2_spec_04b_fullsync_device_credential_sync.md](../../changelog/v5/spec/v1/P2_spec_04b_fullsync_device_credential_sync.md) (`V1-1E`)

**Tests**: 严格遵循 TDD（红→绿→重构），核心新增逻辑覆盖率 `≥ 80%`，全量 `-race` 通过。

---

## Phase 1: Connector 扩展接口与 BastionRepository 同步写契约 (Priority: P1) 🎯 MVP

**Goal**: 定义无侵入 `DeviceCredentialFetcher` 可选接口，并在 `BastionRepository`（PG17 + 内存双实现）落地原子保护手工配置的凭据同步写入方法。

**Independent Test**: `go test -race -cover ./internal/connector/... ./internal/repository/...`

- [X] T001 [P] [US1] 在 `internal/connector/interface.go` 定义 `DeviceCredentialRecord` 结构体与 `DeviceCredentialFetcher` 可选扩展接口（不改动 `Connector` 主接口，对应原 Spec T1）。
- [X] T002 [US2] 在 `internal/repository/bastion_repo_test.go` 编写 TDD RED 用例（覆盖 `memBastionRepo` 与 `pgBastionRepo` SQL Mock，对应原 Spec T2 & §8）：
  - `UpsertSyncedCredential` 幂等创建/更新 `created_by='controller_sync'` 凭据，且冲突命中人工创建同名凭据时绝不覆盖其密文与端口；
  - `BindSyncedDeviceCredential` 首次绑定新建 `updated_by='controller_sync'` 记录返回 `bound=true`；
  - 运维手工绑定 `credA`（`updated_by='ops'`）后再次同步返回 `bound=false, err=nil` 且原绑定不变；
  - 运维仅填机房/责任人/管理 IP 覆盖/自定义标签但 `ssh_credential_id IS NULL` 时，无损补齐 `ssh_credential_id` 且所有已填扩展字段 100% 保留。
- [X] T003 [US2] 在 `internal/repository/bastion_repo.go` 为 `BastionRepository` 接口、`pgBastionRepo`（严格对齐 §4.4 参数化 `$1..$6` SQL 与 `pgx.ErrNoRows` 映射）及 `memBastionRepo` 实现 `UpsertSyncedCredential` 与 `BindSyncedDeviceCredential`，使 T002 转绿。

---

## Phase 2: `ControllerConnector` 凭据提取适配与图库零泄漏保证 (Priority: P1) 🎯 MVP

**Goal**: 在 `ControllerConnector` 实现 `DeviceCredentialFetcher`，支持 `peInfo` 内联映射与可选独立端点 `api_paths.device_credentials`，确保 `Collect("Device")` 零密文/明文泄漏。

**Independent Test**: `go test -race -cover ./internal/connector/controller/...`

- [X] T004 [US1] 在 `internal/connector/controller/controller_test.go` 编写 TDD RED 用例（对应原 Spec T3 & §8）：
  - `peInfo` 含 `ssh-username`/`ssh-password`/`ssh-port`/`ssh-private-key` 时，`Collect("Device")` 产出的 `Resource.Properties` 严禁包含任何密码/私钥字段，而 `FetchDeviceCredentials` 准确提取对应 `DeviceCredentialRecord`；
  - 配置独立端点 `api_paths.device_credentials` 与自定义 `credential_field_map` 时优先拉取独立端点并正确映射字段；
  - 控制器响应不含凭据字段时返回空切片零报错。
- [X] T005 [US1] 修改 `internal/connector/controller/api_paths.go`（新增 `DeviceCredentials` 与 `override["device_credentials"]`）、`client.go`（解析 `credential_field_map`）、`api_topology.go`（新增 `FetchDeviceCredentialsRaw`）、`transform.go`（新增 `extractDeviceCredential`）与 `controller.go`（实现 `FetchDeviceCredentials` 及编译期接口检查），使 T004 转绿。

---

## Phase 3: `SyncService` 锁外凭据去重同步与 `cmd/server/main.go` 装配 (Priority: P1)

**Goal**: 在 `SyncService.FullSync` 释放 `GraphLock` 后执行凭据加密去重同步与安全绑定，并在 `cmd/server/main.go` 完成自动装配。

**Independent Test**: `go test -race -cover ./internal/service/...`

- [X] T006 [US1] 在 `internal/service/sync_service_test.go` 编写 TDD RED 用例（对应原 Spec T4 & §8）：
  - 10 台同账号密码设备在 `FullSync` 后去重落库为 1 条 `ssh_credentials`（`CreatedBy == "controller_sync"`），10 台设备均绑定至同一 `cred.ID`，密文可用 `crypto.DecryptAESGCM` 还原，`CredentialsSynced == 10`；
  - 运维手工绑定 `credA`（`updated_by="ops"`）后执行 `FullSync`，绑定保持为 `credA` 且 `CredentialsSkippedManual == 1`；
  - 验证 `FetchDeviceCredentials` 回调执行期间 `GraphLock` 写锁已释放（可立即获取 `RLock()` 零阻塞）；
  - 未配置 32 字节 `BASTION_AES_KEY`、动态开关关闭、连接器未实现接口或拉取报错时均平滑跳过/记脱敏 Warning，绝不阻断 `FullSync` 主流程。
- [X] T007 [US1] 改造 `internal/service/sync_service.go`（新增 `SyncResult.{CredentialsSynced, CredentialsSkippedManual}`、`WithBastionCredentialSync`、`WithCredentialSyncFunc`、`FullSync` 锁外调用 `syncDeviceCredentials` 与 SHA-256 指纹去重缓存），并更新 `cmd/server/main.go`（前置 `bastionRepo` 初始化并在 32 字节 `BASTION_AES_KEY` 就绪时装配选项），使 T006 转绿。

---

## Phase 4: 文档同步与全量验收门禁 (Priority: P2)

- [X] T008 [P] 同步文档（对应原 Spec §7）：
  - 更新 `configs/connectors.yaml`：补充可选 `api_paths.device_credentials` 与 `credential_field_map` 示例注释；
  - 更新 `AGENTS.md` & `CLAUDE.md`（逐字节一致）：在 `SyncService` 与 `Bastion` 模块说明中补充 FullSync 可选凭据同步与人工覆盖保护语义；
  - 更新 `changelog/v5/spec/README.md`：`V1-1E`（篇号 04b）状态由 `[ ]` 更新为 `[x]`。
- [X] T009 运行全量验收门禁（对应原 Spec §9）：
  - `gofmt -l .`、`go vet ./...`、`go build ./...`、`go test -race -cover ./internal/connector/... ./internal/repository/... ./internal/service/...`（核验覆盖率 `≥ 80%`）、`go test -race -short ./...`、`golangci-lint run --new-from-rev=main --timeout=5m`、`diff -q AGENTS.md CLAUDE.md`、零业务 Cypher `grep`；
  - 输出 Spec 级验收报告与分拆 commit 计划（代码按模块拆分，文档独立提交）。
