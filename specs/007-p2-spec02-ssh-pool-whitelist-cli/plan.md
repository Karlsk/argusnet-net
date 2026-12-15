# Implementation Plan: Bastion 受控执行网关 — AI 专属 SSH 连接池、单设备串行有界队列、华为只读白名单与审计

**Branch**: `007-p2-spec02-ssh-pool-whitelist-cli` | **Date**: 2026-12-15 | **Spec**: [spec.md](./spec.md)  
**Source PR Spec**: [P2_spec_02_ssh_pool_whitelist_and_readonly_cli.md](../../changelog/v5/spec/v1/P2_spec_02_ssh_pool_whitelist_and_readonly_cli.md) (`V1-1B`)

## Summary

在 PG17 新增 `000023_ssh_exec_audits.{up,down}.sql` 迁移并扩展 `BastionRepository` 审计读写/更新/分页查询能力；在 `internal/bastion/` 净室自研华为 VRPv8 只读白名单、8KB 头尾清洗截断器、AI 专属长连接 SSH 池（支持真实 `golang.org/x/crypto/ssh` 建连 + 脏 Shell 强制销毁）、单设备 `1+8` 有界串行队列、`singleflight.DoChan` 同命令合并与 15s TTL 缓存；升级 `circuitbreaker.go` 支持 `skip_global_cb` + `ReleaseHalfOpen` 防止单台路由器故障触发全站 503 死锁；新增 REST API（`POST /api/v1/exec/readonly-cli`、`GET /api/v1/bastion/audits`），对 `/mcp` 与 `/mcp/*path` 强制挂载 `middleware.Auth`，升级 `NewNetworkTwinServer(..., opts ...MCPOption)` 条件注册 `run_huawei_readonly_cli` 并同步更新 `handlers/mcp.go` 元数据目录。

## Technical Context

- **Language/Version**: Go 1.26.1（`CGO_ENABLED=0`）
- **Primary Dependencies**:
  - `golang.org/x/crypto/ssh`（BSD-3，已在 `go.mod` direct require）
  - `golang.org/x/sync/singleflight`（BSD-3，已在 `go.mod` indirect，本次升级为 direct require）
  - 标准库 + 已有仓库包（`pkg/crypto`、`pkg/utils`、`internal/repository`、`internal/graph`、`internal/config`）。**零 GPL/AGPL，零新增未审计第三方库**。
- **Storage**: PostgreSQL 17（迁移 `000023` `ssh_exec_audits`）+ 并发安全内存降级实现（拆分于 `internal/repository/bastion_audit_repo.go` 以保证单文件 ≤ 800 行）。
- **Testing**: `go test -race -cover`，使用 Mock `SSHDialer` / Mock `SSHShell`、真实内存 loopback `golang.org/x/crypto/ssh` Mock SSH Server、Mock `DeviceLocator`、`pgMock` 与 Gin 测试引擎，确保 `internal/bastion` 覆盖率 `≥ 85%`。
- **Constraints**:
  - 单文件 ≤ 800 行（目标 ≤ 450 行）；
  - 严禁打印或返回任何明文密码/私钥；
  - AI SSH 池与人类 WebSSH（`spec_04`）物理隔离；
  - 严禁引入原始 Cypher（`DeviceLocator` 使用 `GraphDB.GetNodeByURI`）。

## Constitution Check

| 原则 | 门禁要求 | 符合性评估 |
|------|----------|-----------|
| I. 分层 IR 架构与单向依赖边界 | `Handler/MCP → bastion.Gateway → BastionRepository / DeviceLocator(GraphDB)`；零循环导入 | **PASS** — `DeviceLocator` 薄接口彻底解耦 `bastion` 与 `graph` |
| II. 本体驱动 | 不改动本体 YAML，不硬编码绕过 Schema | **PASS** |
| III. 双图驱动兼容与零业务 Cypher | `GraphDeviceLocator` 仅调用 `GraphDB.GetNodeByURI(ctx, "default", "device:"+deviceUID)` | **PASS** — 零原始 Cypher |
| IV. 并发安全与锁纪律 | 单设备 `queueGate (1+8)` + `execLock (1)`、`singleflight.DoChan`、`sync.RWMutex` 缓存与池管理、`ReleaseHalfOpen` 防死锁 | **PASS** — 全链路 `-race` 验证 |
| V. 安全、脱敏与零破坏契约 | 白名单硬拦截、`enforce_readonly_cred`、`/mcp` + `/mcp/*path` 强制 `middleware.Auth`、`skip_global_cb`、条件注册保留原 8 个 MCP 工具兼容 | **PASS** |
| VI. 质量、TDD 与开源协议合规 | BSD-3 净室自研、TDD 先测后写、`internal/bastion` ≥ 85%、`golangci-lint` 零新增告警 | **PASS** |

## Project Structure

### Documentation (this feature)

```text
specs/007-p2-spec02-ssh-pool-whitelist-cli/
├── spec.md                              # 需求与验收规范
├── plan.md                              # 本实现规划
├── research.md                          # 白名单规则、Shell 协议状态机与熔断器设计
├── data-model.md                        # PG17 ssh_exec_audits 表结构与 Go 模型
├── quickstart.md                        # 本地验证命令清单
├── contracts/
│   └── bastion-gateway-contract.md      # 冻结接口、路由、错误码与 MCP 契约
├── checklists/
│   └── requirements.md                  # 规范质量清单 (16/16)
└── tasks.md                             # TDD 粒度任务清单（Step 5 生成）
```

### Source Code (repository root)

```text
internal/
├── repository/
│   ├── migrations/
│   │   ├── 000023_ssh_exec_audits.up.sql             # [新增]
│   │   └── 000023_ssh_exec_audits.down.sql           # [新增]
│   ├── bastion_repo.go                               # [修改] BastionRepository 接口追加 4 审计方法，memBastionRepo 增加 audits 切片
│   ├── bastion_audit_repo.go                         # [新增] SSHExecAudit / AuditFilter + PG & Mem 4 审计方法实现（控文件大小）
│   └── bastion_repo_test.go                          # [修改] 补充 PG Mock 与 Mem 审计 CRUD/分页过滤/64KB 截断单测
├── bastion/
│   ├── whitelist.go                                  # [新增] ValidateHuaweiReadonlyCommand + 哨兵错误
│   ├── whitelist_test.go                             # [新增] 25+ 正反向白名单/大表/发包/注入单测
│   ├── cleaner.go                                    # [新增] CleanAndTruncateOutput (ANSI 剥离 + 8KB 前80/后40头尾截断)
│   ├── cleaner_test.go                               # [新增] 清洗与截断单测
│   ├── pool.go                                       # [新增] SSHDialer / SSHShell 接口、真实 x/crypto/ssh DefaultSSHDialer、AI 专属长连接池与脏 Shell 销毁
│   ├── gateway.go                                    # [新增] DeviceLocator / OutputParser / Gateway (15s TTL 缓存 + singleflight.DoChan + 1+8 有界串行队列 + 审计落库)
│   ├── pool_test.go                                  # [新增] 1+8 队列、Fast-Fail、singleflight 合并与独立取消、15s 缓存、脏 Shell 销毁、真实 Mock SSH Server 冒烟测试
│   └── gateway_test.go                               # [新增] DeviceLocator、mgmt_ip 优先级、权限拒绝、OutputParser 二元降级与全路径审计单测
├── api/
│   ├── response/
│   │   └── response.go                               # [修改] 补充 MM=06 全部错误码 (400061, 403062, 404062, 429061, 500061)
│   ├── middleware/
│   │   ├── circuitbreaker.go                         # [修改] State() + ReleaseHalfOpen() + skip_global_cb 处理
│   │   └── middleware_test.go                        # [修改] 补充 skip_global_cb 与 HalfOpen 槽位释放防死锁单测
│   ├── handlers/
│   │   ├── bastion.go                                # [新增] BastionHandler (POST /exec/readonly-cli + GET /bastion/audits + Swagger)
│   │   ├── bastion_test.go                           # [新增] 全错误码映射、skip_global_cb 标记、审计分页单测
│   │   ├── mcp.go                                    # [修改] 补齐 evaluate_blast_radius + run_huawei_readonly_cli + Streamable HTTP 协议说明
│   │   └── mcp_test.go                               # [修改] 更新 9 工具目录与协议断言
│   └── server.go                                     # [修改] HandlerDeps 增加 BastionGateway，注册 /exec/readonly-cli 与 /bastion/audits
├── mcp/
│   ├── registry.go                                   # [修改] NewNetworkTwinServer(..., opts ...MCPOption) + WithBastionGateway 条件注册
│   ├── tools.go                                      # [修改] bastionGateway 薄接口 + handleRunHuaweiReadonlyCLI
│   └── mcp_test.go                                   # [修改] 保持原 8 工具兼容 + 新增 run_huawei_readonly_cli 透传与审计单测
cmd/server/
└── main.go                                           # [修改] 装配 bastion.Gateway，注入 MCP 与 HandlerDeps，对 /mcp 与 /mcp/*path 挂载 middleware.Auth
go.mod                                                # [修改] golang.org/x/sync 升级为 direct require
AGENTS.md / CLAUDE.md                                 # [同步] 记录 run_huawei_readonly_cli、白名单、1+8 队列与脏 Shell 原则
changelog/v5/spec/README.md                           # [同步] V1-1B 勾选 [x]
```

## Complexity Tracking

无宪法违例，无新增未合规依赖。
