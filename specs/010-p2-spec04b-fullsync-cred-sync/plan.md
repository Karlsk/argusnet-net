# Implementation Plan: 受控 SSH 网关增强 — FullSync 自动同步控制器设备 SSH 凭据与无侵入分离接入

**Branch**: `010-p2-spec04b-fullsync-cred-sync` | **Date**: 2026-12-16 | **Spec**: [spec.md](./spec.md)  
**Source PR Spec**: [P2_spec_04b_fullsync_device_credential_sync.md](../../changelog/v5/spec/v1/P2_spec_04b_fullsync_device_credential_sync.md) (`V1-1E`)

## Summary

在完全保留 `spec_01` 凭据表与图库物理隔离架构的前提下，为 `SyncService.FullSync` 增加无侵入、可选的设备 SSH 凭据自动同步能力：
1. 在 `internal/connector/interface.go` 定义可选扩展接口 `DeviceCredentialFetcher` 与 `DeviceCredentialRecord`；
2. 在 `internal/connector/controller/` 实现 `ControllerConnector.FetchDeviceCredentials`（支持可选 `api_paths.device_credentials` 与 `credential_field_map`，确保 `Collect("Device")` 零密文/明文泄漏）；
3. 在 `internal/repository/bastion_repo.go` 新增 `UpsertSyncedCredential` 与 `BindSyncedDeviceCredential`（PG17 + 内存双实现），原子保护运维手工凭据与已填扩展属性；
4. 在 `internal/service/sync_service.go` 接入 `WithBastionCredentialSync` / `WithCredentialSyncFunc` 与锁外凭据同步（按 SHA-256 指纹去重、AES-256-GCM 加密、失败仅记脱敏 Warning 不阻断主流程），并在 `cmd/server/main.go` 完成装配。

## Technical Context

- **Language/Version**: Go 1.26.1（module `gitlab.com/pml/network-digital-twin`，`CGO_ENABLED=0` 静态编译）
- **Dependencies**: 零新增第三方依赖（复用 Go 标准库 `crypto/sha256` 与仓内 `pkg/crypto`、`pkg/utils`）
- **Storage**: 复用 `000022` `ssh_credentials` 与 `device_ext_attrs` 表（零新迁移）
- **Testing**: TDD 表驱动单测（PG SQL Mock + 内存仓储 + `httptest` Mock 控制器 + `SyncService` 端到端 `-race`），核心新增逻辑覆盖率 `≥ 80%`

## Constitution Check

- **Principle I (Layered IR)**: Connector 只产出 `Resource` / `DeviceCredentialRecord`，图节点 `Properties` 严禁包含任何凭据字段，零业务 Cypher。
- **Principle II (Interface-First & DI)**: 通过可选能力接口 `DeviceCredentialFetcher` 与 `SyncOption` 函数式选项注入，无全局变量与 `init()`。
- **Principle IV (TDD)**: 按 `RED → GREEN → REFACTOR` 逐任务推进，`-race` 全绿且覆盖率 `≥ 80%`。
- **Principle V (Concurrent Safety via GraphLock)**: `FullSync` 在 `BulkCreate` 与快照内存捕获后立即释放 `GraphLock` 写锁，锁外执行凭据同步，不阻塞并发读。
- **Principle VI (Error Handling & Storage)**: PG17 参数化 `$1..$6` + `ON CONFLICT ... WHERE` 原子保护；错误包装 `%w`；非致命错误降级为脱敏 Warning。
- **Principle VII (Security & License)**: AES-256-GCM 密文落盘；日志与图库与 API 响应严禁明文密钥；零新增第三方依赖，零 GPL/AGPL。

## Project Structure (Deliverables Mapping)

```text
internal/connector/
└── interface.go                         # [MOD] DeviceCredentialRecord + DeviceCredentialFetcher

internal/connector/controller/
├── api_paths.go                         # [MOD] ControllerAPIPaths.DeviceCredentials + override["device_credentials"]
├── client.go                            # [MOD] 解析可选 credential_field_map 配置
├── api_topology.go                      # [MOD] FetchDeviceCredentialsRaw（优先独立端点，回退 FetchDevices）
├── transform.go                         # [MOD] extractDeviceCredential（严格与 transformDevice 隔离）
├── controller.go                        # [MOD] ControllerConnector.FetchDeviceCredentials + 接口编译断言
└── controller_test.go                   # [MOD] peInfo 内联提取、独立端点、无凭据空切片、Collect 零泄漏单测

internal/repository/
├── bastion_repo.go                      # [MOD] BastionRepository + pgBastionRepo + memBastionRepo 实现 UpsertSyncedCredential / BindSyncedDeviceCredential
└── bastion_repo_test.go                 # [MOD] 内存 + PG SQL Mock 单测（手工保护、空凭据补齐、扩展字段保留）

internal/service/
├── sync_service.go                      # [MOD] SyncResult 统计字段 + WithBastionCredentialSync/Func + 锁外去重同步
└── sync_service_test.go                 # [MOD] 10 台同指纹去重、手工跳过、无 AES 密钥/无接口平滑跳过、锁外并发读单测

cmd/server/
└── main.go                              # [MOD] 前置 bastionRepo 初始化并在 32B AESKey 就绪时注入 WithBastionCredentialSync

configs/
└── connectors.yaml                      # [MOD] 补充可选 api_paths.device_credentials 与 credential_field_map 注释示例
```
