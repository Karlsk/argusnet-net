# spec 02 | Bastion 受控执行网关 — AI 专属 SSH 连接池、单设备串行有界队列、华为只读白名单与审计

- **状态**：`冻结待实施`
- **篇号顺序**：02（预估工时：`1.5 人天`）
- **对应 PR**：`V1-1B`（见 `changelog/v5/spec/README.md` §2.1）
- **上位契约**：`设计文档/网络运维基础平台/03_内嵌SSH受控网关与WebSSH终端详细设计.md` §2.2, §3.1-§3.2；`P2_PRD` §3.1
- **前置依赖**：`P2_spec_01_device_ext_and_ssh_credentials`、`P2_spec_05_graphdb_typed_interface_and_pg_store`（依赖 `GraphDB.GetNodeByURI`）
- **下游消费者**：`P2_spec_03`（挂载华为回显 JSON 解析器）、`P2_spec_04`（复用凭据与审计表，但 SSH 连接物理隔离）、`P2_spec_12`（复用 `skip_global_cb` 与 `MCPOption`）、`P2_spec_18`/`19`/`20`

## 1. 背景与范围

现有 SDN 控制器 `oper-rpc` 仅能查询 5 种固定信息，无法满足 P4 多智能体协作诊断华为 NE8000 时查询光模块功率、BFD 诊断码、SRv6 TE Policy 详情与实时 `ping/tracert` 的需求。本篇基于 Go 官方 `golang.org/x/crypto/ssh`（BSD-3，100% 净室自研，严禁复制任何 AGPL 代码）构建面向 AI/MCP 的内嵌受控只读执行网关：
- 实现华为 VRPv8 只读命令白名单、15s 内存 TTL 缓存、同命令 `singleflight` 合并；
- 实现 **单设备执行并发 = 1 + 有界等待队列（默认长度 = 8）**（既容纳多 Agent 协作并发查同台设备不误杀，又在异常风暴时 Fast-Fail 拒绝保护路由器 CPU）；
- 实现 **AI 专属长连接池**（与人类 WebSSH **100% 物理隔离**，每设备最多占 1 个 VTY，脏 Shell 强制销毁杜绝串话）；
- 补齐 `DeviceLocator` 设备管理 IP 解析、非高频 CLI 清洗与 8KB 智能头尾截断降级、全量 PG17 审计，并暴露 REST API 与 MCP 工具 `run_huawei_readonly_cli`。

本篇**不包含** 8 条华为回显的精细化 JSON 字段解析（留给 `spec_03`，本篇预留 `OutputParser` 钩子默认走纯文本降级返回），**不包含**浏览器交互式 WebSSH（留给 `spec_04`）。

## 2. 本篇交付物表

| # | 交付物 | 落位（基于 `NetworkDigitalTwinPlatform main` 真实目录） | 类型 |
|---|---|---|---|
| 1 | PG17 审计表迁移脚本 | `internal/repository/migrations/000023_ssh_exec_audits.{up,down}.sql` | 新增 |
| 2 | 华为 VRPv8 只读白名单、大表/发包防护校验器与通用文本清洗/头尾截断器 | `internal/bastion/whitelist.go` + `internal/bastion/cleaner.go` | 新增 |
| 3 | AI 专属 SSH 长连接池、单设备串行有界队列 (`1+8`)、`singleflight` (`golang.org/x/sync` 升级为 direct require) 与 15s TTL 缓存 | `internal/bastion/pool.go` + `internal/bastion/gateway.go` + `go.mod` | 新增/修改 |
| 4 | 审计写入/更新/单条与分页查询仓储方法与 `MM=06` 错误码补充 | `internal/repository/bastion_repo.go` + `internal/api/response/response.go` | 修改 |
| 5 | 受控只读执行 API、审计查询 Handler、`/mcp` + `/mcp/*path` 补齐 `middleware.Auth` 及 `circuitbreaker.go` 外部故障跳过（含 HalfOpen 释放防死锁） | `internal/api/handlers/bastion.go` + `internal/api/middleware/circuitbreaker.go` + `internal/api/server.go` + `cmd/server/main.go` | 新增/修改 |
| 6 | 升级 `NewNetworkTwinServer(..., opts ...MCPOption)` 并注册 `run_huawei_readonly_cli`，同步修复 `handlers/mcp.go` 存量目录缺漏（补齐 `evaluate_blast_radius` 与 Streamable HTTP 说明）及测试 | `internal/mcp/tools.go` + `internal/mcp/registry.go` + `internal/mcp/mcp_test.go` + `internal/api/handlers/mcp.go` + `internal/api/handlers/mcp_test.go` | 修改 |

## 3. 数据库设计

### 3.1 `ssh_exec_audits`
- **迁移落位**：`internal/repository/migrations/000023_ssh_exec_audits.up.sql` & `.down.sql`
- **列清单**：`id BIGSERIAL PRIMARY KEY`、`trace_id VARCHAR(64) NOT NULL DEFAULT ''`、`actor_type VARCHAR(16) NOT NULL`（`AI_AGENT`/`HUMAN_WEBSSH`）、`actor_id VARCHAR(64) NOT NULL`、`device_uid VARCHAR(128) NOT NULL`（统一经 `utils.NormalizeDeviceUID` 去前缀）、`hostname VARCHAR(128) NOT NULL`、`mgmt_ip VARCHAR(64) NOT NULL`、`command_text VARCHAR(1024) NOT NULL`、`exec_status VARCHAR(32) NOT NULL`（`RUNNING`/`SUCCESS`/`CACHE_HIT`/`BLOCKED_WHITELIST`/`DEVICE_BUSY`/`QUEUE_TIMEOUT`/`TIMEOUT`/`ERROR`，含 `spec_04` 活跃会话 `RUNNING` 状态）、`cost_ms INT NOT NULL DEFAULT 0`、`raw_output TEXT NOT NULL DEFAULT ''`、`parsed_jsonb JSONB DEFAULT NULL`、`cast_file_path VARCHAR(256) NOT NULL DEFAULT ''`、`created_at TIMESTAMPTZ(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3)`
- **索引**：`idx_ssh_audit_trace (trace_id)`、`idx_ssh_audit_dev_time (device_uid, created_at DESC)`

## 4. 冻结契约

### 4.1 导出符号
- `bastion.ValidateHuaweiReadonlyCommand(rawCmd string) (cleanCmd string, isProbeCmd bool, err error)`（`isProbeCmd=true` 标识 `ping`/`tracert`，用于放宽执行超时至 `15s`）
- `bastion.CleanAndTruncateOutput(raw, command string, maxBytes int) (cleaned string, totalLines int, truncated bool)`（默认 `maxBytes = 8192`）
- `bastion.DeviceLocator` 薄接口：`ResolveDevice(ctx context.Context, deviceUID string) (hostname, mgmtIP string, err error)`（由 `GraphDB.GetNodeByURI(ctx, "default", "device:"+deviceUID)` 实现，消除 Gateway 与图层的循环依赖）
- `bastion.OutputParser` 接口：`Parse(command string, cleanedOutput string) (structured map[string]any, complete bool)`
- `bastion.NewGateway(repo repository.BastionRepository, locator DeviceLocator, cfg config.BastionConfig, dialer SSHDialer, parser OutputParser) *Gateway`
- `(g *Gateway) ExecReadonlyCLI(ctx context.Context, req ExecRequest) (*ExecResponse, error)`
- **防偏移核心伪代码（`BastionRepository` 审计方法 + `singleflight.DoChan` 防误取消 + `circuitbreaker.go` HalfOpen 释放）**：

```go
// 1) internal/repository/bastion_repo.go 追加审计接口（供 spec_02 与 spec_04 共同复用）
CreateAudit(ctx context.Context, audit *SSHExecAudit) (int64, error)
UpdateAudit(ctx context.Context, id int64, status string, costMs int, cmdText, castPath string) error
GetAuditByID(ctx context.Context, id int64) (*SSHExecAudit, error)
ListAudits(ctx context.Context, filter AuditFilter) ([]SSHExecAudit, int, error)

// 2) internal/bastion/gateway.go — singleflight.DoChan 避免 Caller A 取消连坐 Caller B
ch := g.sfGroup.DoChan(cacheKey, func() (any, error) {
    execCtx, cancel := context.WithTimeout(context.Background(), cmdTimeout)
    defer cancel()
    return g.runQueuedSSH(execCtx, deviceUID, cleanCmd, isProbeCmd)
})
select {
case <-ctx.Done():
    return nil, ctx.Err()
case res := <-ch:
    if res.Err != nil { return nil, res.Err }
    return res.Val.(*ExecResponse), nil
}

// 3) internal/api/middleware/circuitbreaker.go — skip_global_cb 必须释放 HalfOpen 槽位防永久 503 死锁！
if skip, _ := c.Get("skip_global_cb"); skip == true {
    if cb.State() == StateHalfOpen {
        cb.ReleaseHalfOpen() // 仅复位 halfOpenPending=false，不计失败也不切 Open
    }
    return
}
```

### 4.2 路由与 MCP 契约
- `POST /api/v1/exec/readonly-cli`
  - 入参：`device_uid`（自动归一化去 `device:` 前缀）、`command`、`trace_id`、`caller_id`
  - 出参（**二元清晰降级契约**）：
    - `audit_id int64`、`device_uid`、`command`、`cached bool`、`cost_ms int`
    - `output_format string`：**`"json"`**（命中 `spec_03` 完整解析） | **`"text"`**（非高频命令或解析不完整时直接降级纯文本）
    - `structured_output map[string]any`（仅 `output_format == "json"` 时返回）
    - `raw_output string`（仅 `output_format == "text"` 时返回经过基础清洗 + 8KB 智能头尾截断的文本）
    - `truncated bool`、`total_lines int`、`ai_hint string`（截断时提示追加 `| include <keyword>` 或凭 `audit_id` 查原文）
- `GET /api/v1/bastion/audits`（分页查询，支持按 `trace_id`、`device_uid`、`actor_type`、`exec_status` 过滤）
- MCP 工具：`run_huawei_readonly_cli`（在 `internal/mcp/registry.go` 通过 `NewNetworkTwinServer(..., opts ...MCPOption)` 的 `WithBastionGateway(g)` 可选注入；**条件注册约定**：仅当对应 `MCPOption` 非 nil 时注册该扩展工具，保证既有 4 参数调用与原有 8 工具单测 100% 兼容；同时在 `internal/api/handlers/mcp.go` 顺手补齐既有缺失的 `evaluate_blast_radius` 元数据与 `run_huawei_readonly_cli`，并将 `Protocol` 更新为 `"Streamable HTTP / JSON-RPC 2.0"`）；
- **MCP HTTP 安全红线**：`cmd/server/main.go` 中须同时对 `/mcp` 与 `/mcp/*path` 挂载 `middleware.Auth(cfg.Auth)`（避免 Gin `POST /mcp` 触发 307 重定向丢失 Body），彻底封堵免鉴权通过 MCP 直连核心路由器发命令的风险。

### 4.3 错误语义
- `400061` (`CodeBastionCommandBlocked`)：命中非白名单、禁用关键字、多行注入或大表无过滤保护
- `403062` (`CodeBastionPrivilegeDenied`)：目标设备绑定凭据为非 `READ_ONLY` 且配置强制开启 `enforce_readonly_cred=true`
- `404061` (`CodeBastionCredentialNotFound`)：目标设备未绑定有效 SSH 凭据
- `404062` (`CodeBastionDeviceOrIPNotFound`)：目标设备在图库中不存在或未解析到可用 `management_ip`
- `429061` (`CodeBastionDeviceBusy`)：单设备有界队列已满（`1 执行 + 8 排队` 超限立即 Fast-Fail）或排队等待超 `queue_wait_timeout (15s)`
- `500061` (`CodeBastionSSHFailed`)：SSH 连接中断或命令执行超时（`display` 默认 `10s`，`ping/tracert` 默认 `15s`）；**防全站误熔断铁律**：返回 `500061` 前必须调用 `c.Set("skip_global_cb", true)`，并在 `internal/api/middleware/circuitbreaker.go` 中忽略带该标记的请求，杜绝单台故障路由器 SSH 不通触发全站 `SharedCB` 熔断导致整个 P2 503 不可用。

### 4.4 SQL 契约
- 无论执行成功、命中缓存、队列拒绝还是被白名单拦截，均写入 `ssh_exec_audits`（`raw_output` 落库截断上限 `64KB` 防单行过大）。

## 5. 行为语义

- **完整请求流水线**：
  1. `NormalizeDeviceUID` + `ValidateHuaweiReadonlyCommand` 白名单硬拦截（严禁 `\r`/`\n`/`;`/`&&`/`||` 及 `system-view`/`undo`/`reset`/`reboot`/`save`/`commit`/`delete`/`format`/`shutdown`/`debugging`/`stelnet`；管道符后仅允许 `include|exclude|begin|section`；`ping`/`tracert` 校验 `-c <= 5`、`-s <= 1500`；拦截无前缀过滤的 `display bgp routing-table` / `display ipv6 routing-table`）；
  2. **15s 进程内 TTL 缓存**：同 `(device_uid, md5(cleanCmd))` 命中直接返回 `cached: true`（不进队列）；
  3. **`singleflight` 同命令并发合并**：同一时刻多个 Agent 查同一设备同一条命令时，合并为 1 个队列名额与 1 次 SSH 执行，全部调用方共享结果；
  4. **单设备执行并发 = 1 + 有界等待队列（默认长度 = 8）**：
     - 外层非阻塞入队闸门 `queueGate`（容量 `1 + per_device_queue_size`，默认 `9`）：超出立即 Fast-Fail 返回 `429061`，杜绝 goroutine 无界堆积；
     - 内层串行执行锁 `execLock`（容量 `1`）：等待前序命令释放（上限 `queue_wait_timeout = 15s`，并响应 `ctx.Done()` 提前出队）；
  5. **管理 IP 与权限解析**：`mgmt_ip` 优先级为 `device_ext_attrs.mgmt_ip_override > DeviceLocator.ResolveDevice (GraphDB Device.management_ip)`；校验凭据 `privilege_level`；
  6. **AI 专属 SSH 池与脏 Shell 强销毁铁律**：
     - **与 `spec_04` WebSSH 100% 物理隔离**（WebSSH 走独立直连，不碰 AI 池也不占 AI 队列）；
     - 每设备池内最多维护 1 条 `*ssh.Client` + 1 个专属只读 Shell（空闲 `180s` 回收），建连发送 `screen-length 0 temporary`；
     - 读流上限 `256KB`（遇残留 `---- More ----` 自动发 `q` 退出并标记截断）；**仅当完整读到用户视图 `<sysname>` 且无错才放回复用**；凡发生超时（`10s`/`15s`）、`ctx` 取消、断流或提示符异常（如出现 `[sysname]`），**立即 `Close()` 销毁该 Shell** 绝不复用于下一条命令；
  7. **二元降级输出**：`parser.Parse` 返回 `complete == true` → `output_format = "json"`；否则 → `output_format = "text"`，经 `CleanAndTruncateOutput` 剥离 ANSI/首尾提示符，超 `8KB` 时保留 **前 80 行 + 省略提示 + 后 40 行**。

## 6. 任务清单（TDD 粒度）

- [ ] T1: 编写 `000023_ssh_exec_audits.{up,down}.sql`、`BastionRepository` 完整审计读写/更新/单条查询方法及 `MM=06` 错误码补充
- [ ] T2: 实现 `internal/bastion/whitelist.go` + `cleaner.go`（覆盖 25+ 攻击/正常命令与 8KB 头尾截断单测）
- [ ] T3: 实现 `internal/bastion/pool.go` + `gateway.go`（抽象 `SSHDialer` 与 `DeviceLocator` 接口），验证单设备 `1+8` 队列、`singleflight.DoChan` 独立取消隔离、两段超时与脏 Shell 销毁单测
- [ ] T4: 实现 `internal/api/handlers/bastion.go`、`circuitbreaker.go` `skip_global_cb` + `ReleaseHalfOpen` 修复、`/mcp` + `/mcp/*path` 鉴权路由及 MCP `run_huawei_readonly_cli`（同步更新 `registry.go`、`handlers/mcp.go` 与两端单测）
- [ ] T5: 运行 `go test -race ./internal/bastion/... ./internal/mcp/... ./internal/api/...` 与 `PATH="$(go env GOPATH)/bin:$PATH" golangci-lint run --timeout=5m`

## 7. 文档同步

- [ ] `AGENTS.md` & `CLAUDE.md`：记录 `run_huawei_readonly_cli` MCP 工具、白名单红线、单设备有界串行队列参数与脏 Shell 销毁原则
- [ ] Swagger 注解更新 `/api/v1/exec/readonly-cli` 与 `/api/v1/bastion/audits`
- [ ] `changelog/v5/spec/README.md`：`V1-1B` 勾选 `[x]`

## 8. 测试清单

| 测试点 | 落位 | 关键断言 |
|---|---|---|
| 白名单正反向用例（含换行/分号/全表/超大Ping） | `internal/bastion/whitelist_test.go` | 全部越权与大表命令返回 `CodeBastionCommandBlocked`；`ping`/`tracert` 标 `isProbeCmd=true` |
| 单设备 `1+8` 有界队列与满队 Fast-Fail | `internal/bastion/pool_test.go` | 并发 6 条不同命令串行依次全部成功；并发 12 条时第 10~12 条 0ms 立即返回 `CodeBastionDeviceBusy` |
| `singleflight` 合并与 15s 幂等缓存 | `internal/bastion/pool_test.go` | 5 协程同时发同一条命令，Mock Dialer 仅真实执行 1 次；15s 内再发返回 `cached=true` |
| 命令超时触发脏 Shell 强制销毁不串话 | `internal/bastion/pool_test.go` | 第 1 条命令超时后原 Shell `Close()` 被调用，第 2 条命令自动新建 Shell 且无残余脏字符 |
| 非高频 CLI 清洗与 8KB 头尾截断 | `internal/bastion/cleaner_test.go` | 剥离 ANSI 与 `<sysname>`；200 行文本保留前 80 行 + 后 40 行并置 `truncated=true` |
| MCP 工具透传与 `GET /api/v1/mcp/tools` 目录可见 | `internal/mcp/mcp_test.go` + `internal/api/handlers/mcp_test.go` | 审计表新增 `actor_type=AI_AGENT` 记录且 `/api/v1/mcp/tools` 包含 `run_huawei_readonly_cli` |

## 9. 验收门

- [ ] `go build ./... && go test -race ./...` 全绿，零竞态
- [ ] `internal/bastion` 覆盖率 `≥ 85%`
- [ ] 核查 `go.mod` 无任何 GPL/AGPL 依赖引入
- [ ] 手工用 Mock SSH Server 冒烟验证多并发排队、超时重建、二元降级输出与审计落库

## 10. 可提交节点

- 建议 commit：`feat(bastion): implement AI-only SSH pool, bounded per-device serial queue, whitelist and MCP tool（spec 02，PR V1-1B）`
