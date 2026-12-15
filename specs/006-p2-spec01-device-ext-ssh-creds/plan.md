# Implementation Plan: Bastion & CMDB 扩展 — 设备人工扩展属性与 AES 加密 SSH 凭据管理

**Branch**: `006-p2-spec01-device-ext-ssh-creds` | **Date**: 2026-12-14 | **Spec**: [spec.md](./spec.md)  
**Source PR Spec**: [P2_spec_01_device_ext_and_ssh_credentials.md](../../changelog/v5/spec/v1/P2_spec_01_device_ext_and_ssh_credentials.md) (`V1-1A`)

## Summary

在 PostgreSQL 17 中新增 `000022_device_ext_and_ssh_creds.{up,down}.sql` 迁移（建表 `ssh_credentials` 与 `device_ext_attrs`），实现无内部依赖的 `pkg/crypto`（AES-256-GCM 加解密）与 `pkg/utils.NormalizeDeviceUID`，构建 PG17 + 内存双实现 `repository.BastionRepository`，补充 `config.BastionConfig`（含 `BASTION_AES_KEY` 覆盖）与 `response` `MM=06` 错误码，实现 `auth_helper.go` 与 `device_ext.go` 6 个 REST API 端点（强制脱敏、防误删、参数校验与 Swagger 注解），并在 `AnalysisService.QueryTopologyPaged` 中通过 `WithAnalysisBastionRepo` 在查询 `Device` 时左联合入 `_ext` 扩展属性（容错降级），完成 Wave 2 首篇安全数据基座建设。

## Technical Context

- **Language/Version**: Go 1.26.1（`CGO_ENABLED=0`）
- **Primary Dependencies**: 标准库（`crypto/aes`、`crypto/cipher`、`crypto/rand`、`encoding/base64`、`encoding/json`、`errors`、`fmt`、`log/slog`、`net/http`、`strconv`、`strings`、`sync`、`time`）+ 已有依赖（`gin-gonic/gin`、`jackc/pgx/v5`、`spf13/viper`）。**零新增第三方依赖**。
- **Storage**: PostgreSQL 17（迁移 `000022`，参数化 `$1, $2` + `ON CONFLICT DO UPDATE` + `JSONB`）+ 并发安全内存降级实现 `memBastionRepo`。
- **Testing**: `go test -race -cover`，使用 `pgMockQuerier`（已有 `pg_mock_test.go`）覆盖 PG 仓储 SQL 路径、使用 `memBastionRepo` 与 `PGMemoryGraph` 覆盖同步不覆盖与 Handler 脱敏断言。
- **Target Platform**: macOS / Linux 服务进程。
- **Constraints**:
  - 严禁循环依赖：`pkg/crypto` 与 `pkg/utils` 为零内部依赖叶子包。
  - 强制脱敏：`EncryptedSecret` 标注 `json:"-"`，任何 API 与日志不输出明文密码/私钥或密文。
  - 单文件 ≤ 800 行（建议 ≤ 400 行）、`golangci-lint` 零新增告警、零 GPL/AGPL。
  - 环境边界：本地冷克隆无 `internal/webfs/dist`、无 Docker daemon、未安装 `swag` CLI，将在验收报告中明示。

## Constitution Check

| 原则 | 门禁要求 | 符合性评估 |
|------|----------|-----------|
| I. 分层 IR 架构与单向依赖边界 | `Handler → Repository / Config`，`Service → Repository`（经选项注入），`pkg/*` 零内部依赖 | **PASS** — 杜绝 `repository ↔ bastion` 循环导入 |
| II. 本体驱动（YAML Schema） | 不改动本体 YAML，不提前引入手动非控制器设备 | **PASS** — `spec_16` 留待 V3 |
| III. 双图驱动兼容与零业务 Cypher | 业务层不引入任何原始 Cypher | **PASS** — `AnalysisService` 仅扩展 `QueryTopologyPaged` 的后置 `_ext` 批量合入 |
| IV. 并发安全与锁纪律 | `memBastionRepo` 使用 `sync.RWMutex` + 深拷贝返回；`AnalysisService` 不在 `GraphLock` 内执行不必要重锁或阻断主路径 | **PASS** — `BatchGetDeviceExtAttrs` 失败仅 `slog.Warn` 降级，且可在释放 `GraphLock` 之后（或仅按页内设备集合轻量批量查询）完成合入，避免把外部 PG I/O 放进 `GraphLock` 锁内！ |
| V. 安全、脱敏与零破坏契约 | AES-256-GCM 落盘、`json:"-"` 强制脱敏、`has_secret: bool`、32 字节密钥校验、统一 `response` 信封与 6 位 `HHHMMX` 错误码 | **PASS** — 严格落实安全红线 |
| VI. 质量、TDD 与开源协议合规 | TDD 红→绿、`-race`、`≥ 80%` 覆盖、`000022` 可逆迁移、零 GPL/AGPL | **PASS** — 全门禁覆核 |

> **锁纪律优化细节（严格遵守 `AGENTS.md` “禁止在锁内执行不可控外部网络阻塞 I/O”）**：在 `AnalysisService.QueryTopologyPaged` 中，图读取（`ListNodes` + `GetNeighbors`）在 `s.lock.RLock()` 内完成并立即释放读锁，随后再调用 `s.bastionRepo.BatchGetDeviceExtAttrs(ctx, uids)`（可能访问 PG17 网络 I/O）合入 `_ext` 字段，既完全满足行为语义又严格遵守锁纪律！

## Project Structure

### Documentation (this feature)

```text
specs/006-p2-spec01-device-ext-ssh-creds/
├── spec.md                              # 需求与验收规范
├── plan.md                              # 本实现规划
├── research.md                          # 设计决策与边界调研
├── data-model.md                        # PG17 表结构与 Go 领域实体
├── quickstart.md                        # 本地验证命令清单
├── contracts/
│   └── bastion-cred-ext-contract.md     # 冻结接口、路由、错误码与 SQL 契约
├── checklists/
│   └── requirements.md                  # 规范质量清单 (16/16)
└── tasks.md                             # TDD 粒度任务清单（Step 5 生成）
```

### Source Code (repository root)

```text
pkg/
├── crypto/
│   ├── aes.go                           # [新增] EncryptAESGCM / DecryptAESGCM (AES-256-GCM)
│   └── aes_test.go                      # [新增] 随机 Nonce、防篡改、非法密钥长度单测
└── utils/
    ├── uri.go                           # [修改] 新增 NormalizeDeviceUID
    └── uri_test.go                      # [修改] 补充 NormalizeDeviceUID 单测
internal/
├── config/
│   ├── config.go                        # [修改] 新增 BastionConfig、默认值、BASTION_AES_KEY 覆盖
│   └── config_test.go                   # [修改] 补充 BastionConfig 与 env 覆盖单测
├── repository/
│   ├── migrations/
│   │   ├── 000022_device_ext_and_ssh_creds.up.sql    # [新增]
│   │   └── 000022_device_ext_and_ssh_creds.down.sql  # [新增]
│   ├── bastion_repo.go                  # [新增] BastionRepository 接口 + PG17 实现 + 内存实现
│   └── bastion_repo_test.go             # [新增] 内存实现 + PG Mock 全方法与边界单测
├── api/
│   ├── response/
│   │   └── response.go                  # [修改] 更新注释 + 新增 MM=06 错误码 (404061, 400062)
│   ├── handlers/
│   │   ├── auth_helper.go               # [新增] currentUsername(c *gin.Context) string
│   │   ├── device_ext.go                # [新增] DeviceExtHandler (6 个 REST 端点 + Swagger 注解)
│   │   └── device_ext_test.go           # [新增] 凭据 CRUD 脱敏/空密钥/防误删/扩展属性/路由共存单测
│   └── server.go                        # [修改] HandlerDeps 增加 BastionRepo/BastionConfig，注册 6 条路由
├── service/
│   ├── analysis_service.go              # [修改] WithAnalysisBastionRepo + QueryTopologyPaged 批量左联合入 _ext
│   └── analysis_service_test.go         # [修改] 补充同步不覆盖 + _ext 合入 + 仓储故障降级单测
cmd/server/
└── main.go                              # [修改] 初始化 bastionRepo、校验 BASTION_AES_KEY、注入 AnalysisService & HandlerDeps
configs/
└── config.yaml                          # [修改] 新增 bastion 配置节
AGENTS.md / CLAUDE.md                    # [同步] 目录地图补充 pkg/crypto/ 与 bastion_repo.go
changelog/v5/spec/README.md              # [同步] V1-1A 勾选 [x]
```

## Complexity Tracking

无宪法违例，无需复杂度豁免说明。
