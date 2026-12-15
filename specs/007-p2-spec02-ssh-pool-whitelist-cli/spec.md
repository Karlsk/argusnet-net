# Feature Specification: Bastion 受控执行网关 — AI 专属 SSH 连接池、单设备串行有界队列、华为只读白名单与审计

**Feature Branch**: `007-p2-spec02-ssh-pool-whitelist-cli`  
**Created**: 2026-12-15  
**Status**: Draft  
**Source PR Spec**: [P2_spec_02_ssh_pool_whitelist_and_readonly_cli.md](../../changelog/v5/spec/v1/P2_spec_02_ssh_pool_whitelist_and_readonly_cli.md) (`V1-1B`)  
**Prerequisites**: `P2_spec_01` (`V1-1A`, `000022`, merged on `main`) & `P2_spec_05` (`V1-2A`, `GraphDB.GetNodeByURI`, merged on `main`)

---

## User Scenarios & Testing *(mandatory)*

### User Story 1 - 华为 VRPv8 只读白名单硬拦截与通用回显清洗/头尾截断 (Priority: P1)

作为平台安全与排障负责人，我希望所有进入受控 SSH 网关的命令在建连之前都经过严格的华为 VRPv8 只读白名单与防注入/大表/发包保护校验，且返回的纯文本 CLI 回显自动剥离 ANSI 控制符、命令回显与首尾提示符，并在超出 8KB 时智能保留前 80 行 + 省略提示 + 后 40 行，确保既杜绝越权变更/路由表拖垮 CPU，又不撑爆 AI Agent 上下文窗口。

**Why this priority**: 白名单是受控网关的最高安全红线，必须在任何 SSH 网络交互前同步阻断危险命令；清洗与头尾截断则是保证二元降级输出对 LLM 友好的基础能力。

**Independent Test**: 运行 `go test -race -cover ./internal/bastion/...` 验证 25+ 正反向命令用例（注入、危险关键字、管道过滤、大表无前缀、超大 ping/tracert）以及 ANSI 清洗与 200 行 8KB 智能头尾截断。

**Acceptance Scenarios**:

1. **Given** 合法华为只读命令（如 `display interface brief`、`display optical-module brief | include Eth`、`ping -c 3 -s 1000 10.0.0.1`、`tracert 10.0.0.1`），**When** 调用 `ValidateHuaweiReadonlyCommand`，**Then** 返回规范化后的 `cleanCmd`、零错误，且 `ping`/`tracert` 准确返回 `isProbeCmd = true`（其余 `display` 返回 `false`）。
2. **Given** 含多行/拼接注入（`\r`/`\n`/`;`/`&&`/`||`）、危险关键字（`system-view`/`undo`/`reset`/`reboot`/`save`/`commit`/`delete`/`format`/`shutdown`/`debugging`/`stelnet`）、非法管道命令（如 `| tee`）、超大发包（`ping -c 10 ...` 或 `ping -s 2000 ...`）或无前缀过滤全表命令（`display bgp routing-table`、`display ipv6 routing-table`），**When** 调用 `ValidateHuaweiReadonlyCommand`，**Then** 返回包裹 `ErrCommandBlocked`（对应 `400061`）的错误。
3. **Given** 含 ANSI 转义序列、命令回显首行、尾行 `<NJ-SCT-R01>` 提示符且超 8KB（如 200 行）的原始回显，**When** 调用 `CleanAndTruncateOutput(raw, cmd, 8192)`，**Then** 剥离 ANSI 与首尾提示符，返回前 80 行 + 省略提示 + 后 40 行，且 `truncated == true`、`totalLines == 200`。

---

### User Story 2 - AI 专属 SSH 长连接池、单设备 `1+8` 有界串行队列、`singleflight` 合并与脏 Shell 强销毁 (Priority: P1)

作为多智能体协作排障平台，我希望在多个 Agent 同时查询同一台华为路由器时：15 秒内的相同命令直接命中内存 TTL 缓存；同一时刻并发的相同命令经 `singleflight.DoChan` 合并为 1 次队列名额与 1 次 SSH 执行且单个调用方取消不连坐其他调用方；同一设备的不同命令按 **1 执行 + 8 排队** 有界串行执行，超限立即 Fast-Fail 返回 `429061`；每设备最多占用 1 个 VTY 长连接（空闲 180s 回收），一旦发生超时、取消、断流或提示符异常（如 `[sysname]`），立即 `Close()` 销毁脏 Shell 绝不复用串话。

**Why this priority**: 这是内嵌 SSH 网关的核心稳定性与并发隔离机制，既防止多 Agent 并发打爆路由器 VTY/CPU，又杜绝超时后残留脏缓冲污染后续命令输出。

**Independent Test**: 使用 Mock `SSHDialer` 与 Mock `DeviceLocator` 运行 `pool_test.go` 与 `gateway_test.go`（含 `-race`），验证 6 并发不同命令全部串行成功、12 并发不同命令第 10~12 条立即 `ErrDeviceBusy`、5 协程同命令 `singleflight` 仅执行 1 次 + Caller A 取消不影响 Caller B、15s 缓存命中、以及超时后原 Shell `Close()` 被调用且下条命令自动新建干净 Shell。

**Acceptance Scenarios**:

1. **Given** `per_device_queue_size = 8`（容量 `1+8 = 9`），**When** 对同一设备并发发送 6 条不同命令，**Then** 串行依次全部执行成功；**When** 并发发送 12 条不同命令，**Then** 第 10~12 条立即 Fast-Fail 返回 `ErrDeviceBusy`（`429061`）。
2. **Given** 5 个协程同时向同一设备发送同一条命令，**When** 并发调用 `ExecReadonlyCLI`，**Then** 底层 Mock SSH 仅真实执行 1 次，5 个调用方共享结果；且当其中 1 个调用方的 `ctx` 提前取消时，仅该调用方返回 `ctx.Err()`，其余 4 个调用方正常获得结果。
3. **Given** 同一命令 15 秒内再次请求，**When** 调用 `ExecReadonlyCLI`，**Then** 直接返回 `cached: true` 且不触发底层 SSH 调用，同时写入 `CACHE_HIT` 审计记录。
4. **Given** 第 1 条命令执行超时（`10s`/`15s`）或读到非用户视图提示符 `[sysname]`，**When** 命令结束并紧接着执行第 2 条命令，**Then** 第 1 个脏 Shell 的 `Close()` 被立即调用销毁，第 2 条命令自动新建 Shell 执行且回显无任何残余脏字符。
5. **Given** 设备在 `device_ext_attrs` 配置了 `mgmt_ip_override`，**When** 执行命令，**Then** 优先使用 `mgmt_ip_override`，未配置时回退 `DeviceLocator.ResolveDevice`（经 `GraphDB.GetNodeByURI` 读取 `management_ip`）；若 `enforce_readonly_cred=true` 且绑定凭据为 `READ_WRITE`，拒绝执行返回 `ErrPrivilegeDenied`（`403062`）。

---

### User Story 3 - PG17 审计持久化、REST API、防全局误熔断与鉴权受控 MCP 工具 (Priority: P1)

作为安全运维管理员与外部 Agent，我希望所有受控 CLI 执行（无论成功、缓存命中、白名单拦截、队列拒绝还是超时失败）均落库 `ssh_exec_audits` 并可通过 `GET /api/v1/bastion/audits` 分页检索；单台故障路由器 SSH 不通返回 `500061` 时标记 `skip_global_cb=true` 不触发全站熔断器（且 HalfOpen 状态正确释放探测槽位防永久 503 死锁）；同时通过受 `middleware.Auth` 保护的 `/mcp` + `/mcp/*path` 暴露 `run_huawei_readonly_cli` MCP 工具，并在 `/api/v1/mcp/tools` 元数据目录同步可见。

**Why this priority**: 补齐端到端合规审计、平台级高可用（防单设备拖垮全站 503）与 MCP 安全鉴权红线。

**Independent Test**: 运行 `internal/repository`、`internal/api/middleware`、`internal/api/handlers` 与 `internal/mcp` 全套单测，验证审计落库与分页过滤、`skip_global_cb` + HalfOpen 槽位释放不死锁、`/mcp` 鉴权拦截、以及 `run_huawei_readonly_cli` 条件注册与目录同步。

**Acceptance Scenarios**:

1. **Given** 外部路由器 SSH 失败导致 `POST /api/v1/exec/readonly-cli` 返回 `500` + `500061` 并设置 `c.Set("skip_global_cb", true)`，**When** 连续失败超过全局熔断器阈值（或恰好在 `HalfOpen` 探测期发生），**Then** 全局熔断器不计入失败次数、不切入 `Open`；且处于 `HalfOpen` 时立即释放 `halfOpenPending` 槽位，后续正常业务请求顺利放行并恢复 `Closed`。
2. **Given** `POST /api/v1/exec/readonly-cli` 与 `GET /api/v1/bastion/audits`，**When** 调用执行（成功/缓存/白名单拦截/队列忙/凭据缺失/设备缺失/权限拒绝/SSH 失败），**Then** 返回对应冻结错误码（`400061`/`403062`/`404061`/`404062`/`429061`/`500061`）与二元清晰降级结构（`output_format: "json" | "text"`），且审计表可按 `trace_id`/`device_uid`/`actor_type`/`exec_status` 精确分页查回。
3. **Given** `NewNetworkTwinServer(a, s, sy, d)` 原 4 参数调用，**When** 未传 `WithBastionGateway`，**Then** 仅注册原有 8 个工具，既有全部单测 100% 兼容；**When** 传入 `WithBastionGateway(gw)`，**Then** 额外注册 `run_huawei_readonly_cli` 并以 `actor_type = "AI_AGENT"` 写入审计，且 `GET /api/v1/mcp/tools` 返回含 `evaluate_blast_radius` 与 `run_huawei_readonly_cli` 的 9 个工具清单与 `"Streamable HTTP / JSON-RPC 2.0"` 协议说明。
4. **Given** `cmd/server/main.go` 挂载的 `/mcp` 与 `/mcp/*path`，**When** 未携带有效 JWT 或静态 API Key 请求 `/mcp`，**Then** 由 `middleware.Auth` 返回 HTTP 401 拒绝访问，且不发生 307 重定向丢失 POST Body。

---

### Edge Cases

- **白名单边界**：
  - 大小写混合关键字（如 `System-View`、`UNDO`、`DisPlay bgp routing-table`）→ 大小写不敏感匹配。
  - 首尾多余空白、连续多空格、制表符 `\t` → 压缩为单空格规范化。
  - 仅允许单条命令且必须以白名单前缀开头（`display `、`ping `、`tracert `）；空串/纯空白拦截。
  - 管道 `|` 仅允许后接 `include` / `exclude` / `begin` / `section`（支持多级合法过滤管道），严禁 `| redirect`、`| tee`、`| save` 或空管道段。
  - `ping`/`tracert` 参数解析：支持 `-a`、`-c <n>`（必须 `1 <= n <= 5`）、`-s <n>`（必须 `1 <= n <= 1500`）、`-m`、`-t`、`-vpn-instance <name>`、`-f`、`-q`、目标 IP/主机名；拒绝非数字 `-c`/`-s`、超限 `-c > 5` 或 `-s > 1500`、以及 `ping -c 5` 缺少目标地址等非法形式；若未指定 `-c`，默认安全放行（或由设备默认 5 包）。
  - 大表保护：`display bgp routing-table`、`display bgp vpnv4 all routing-table`、`display ipv6 routing-table`、`display ip routing-table`（若无具体前缀/IP/mask/`statistics`/`summary` 参数或无 `| include`/`| begin` 过滤）拦截全表拉取，防止路由器 CPU 飙升。
- **Shell 交互与脏连接**：
  - 读流超过 `256KB` 上限 → 立即标记截断并销毁该 Shell（防止剩余未读字节污染下次命令）。
  - 遇到残留 `---- More ----` 分页提示 → 自动发送 `q` 退出分页、标记截断，并确保读回干净用户视图 `<sysname>` 或销毁 Shell。
  - 出现系统视图提示符 `[sysname]` 或交互确认提示 `[Y/N]` → 视为脏 Shell，立即 `Close()` 销毁。
  - 空闲 `180s` 回收：池内空闲连接过期后在下次获取或后台清理时关闭释放 VTY；`Gateway.Close()` 安全关闭所有池内连接且停止清理协程（无 goroutine 泄漏）。
- **审计落库上限**：`raw_output` 落库前按 `64KB`（65536 字节）截断防单行过大；审计写入失败仅 `slog.Warn` 记录不导致已成功执行的诊断结果丢失（同时尽量返回有效 `audit_id`）。
- **配置边界**：`PerDeviceQueueSize <= 0 -> 8`、`QueueWaitTimeoutSec <= 0 -> 15`、`IdleTTLSec <= 0 -> 180`；`OutputParser == nil` 时默认走纯文本降级（`output_format = "text"`）。

---

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001（PG17 迁移 `000023`）**: MUST 新增成对可逆迁移脚本 `internal/repository/migrations/000023_ssh_exec_audits.{up,down}.sql`，建表 `ssh_exec_audits` 及索引 `idx_ssh_audit_trace`、`idx_ssh_audit_dev_time`。
- **FR-002（审计仓储扩展）**: MUST 在 `internal/repository/bastion_repo.go`（与同包 `bastion_audit_repo.go`）扩展 `BastionRepository` 接口，新增 `SSHExecAudit`、`AuditFilter`、`ErrBastionAuditNotFound` 与 4 个方法（`CreateAudit`、`UpdateAudit`、`GetAuditByID`、`ListAudits`），同时提供 PG17 与并发安全内存双实现；`device_uid` 经 `utils.NormalizeDeviceUID` 归一化，`raw_output` 落库截断上限 `64KB`。
- **FR-003（白名单与清洗截断）**: MUST 新增 `internal/bastion/whitelist.go`（`ValidateHuaweiReadonlyCommand`）与 `internal/bastion/cleaner.go`（`CleanAndTruncateOutput`，默认 `maxBytes = 8192`，超限保留前 80 行 + 省略提示 + 后 40 行）。
- **FR-004（AI 专属 SSH 连接池、队列、缓存与网关）**: MUST 新增 `internal/bastion/pool.go` 与 `internal/bastion/gateway.go`，升级 `golang.org/x/sync` 为 `go.mod` 直接依赖（零 GPL/AGPL）：
  - 抽象 `SSHDialer`、`SSHShell`、`DeviceLocator`、`OutputParser` 接口，提供基于 `golang.org/x/crypto/ssh` 的真实 `DefaultSSHDialer`（支持 `PASSWORD` 与 `PRIVATE_KEY` 鉴权）与基于 `GraphDB.GetNodeByURI` 的 `GraphDeviceLocator`；
  - 实现 15s 内存 TTL 缓存（key: `device_uid + md5(cleanCmd)`）、`singleflight.DoChan` 独立取消隔离、单设备 `1 + per_device_queue_size` 有界串行队列（`queueGate` Fast-Fail + `execLock` 15s 等待超时）、每设备 1 条长连接（空闲 180s 回收、`screen-length 0 temporary`、`256KB` 读上限、`---- More ----` 自动 `q`、异常/超时/非 `<sysname>` 提示符立即 `Close()` 销毁脏 Shell）；
  - 实现二元降级输出（`output_format: "json" | "text"`）与全路径审计落库。
- **FR-005（错误码 `MM=06` 补充）**: MUST 在 `internal/api/response/response.go` 补充 `CodeBastionCommandBlocked (400061)`、`CodeBastionPrivilegeDenied (403062)`、`CodeBastionDeviceOrIPNotFound (404062)`、`CodeBastionDeviceBusy (429061)`、`CodeBastionSSHFailed (500061)`。
- **FR-006（熔断器防外部故障误熔断与 HalfOpen 防死锁）**: MUST 修改 `internal/api/middleware/circuitbreaker.go`，为 `circuitBreaker` 与 `CBManager` 增加 `State()` 与 `ReleaseHalfOpen()`，中间件在 `c.Get("skip_global_cb") == true` 时不记录失败并在 `StateHalfOpen` 下释放 `halfOpenPending = false`。
- **FR-007（Bastion REST Handler、路由与 `/mcp` 鉴权）**: MUST 新增 `internal/api/handlers/bastion.go` 实现 `POST /api/v1/exec/readonly-cli`（返回 `500061` 前设置 `c.Set("skip_global_cb", true)`）与 `GET /api/v1/bastion/audits`（含 Swagger 注解）；在 `internal/api/server.go` 注入 `BastionGateway` 与 `BastionRepo` 注册路由；在 `cmd/server/main.go` 装配 `bastion.Gateway`、注入 MCP Server，并同时对 `/mcp` 与 `/mcp/*path` 挂载 `middleware.Auth(cfg.Auth)`。
- **FR-008（MCP 工具扩展与元数据双端同步）**: MUST 升级 `internal/mcp/registry.go` 支持 `NewNetworkTwinServer(..., opts ...MCPOption)` 及 `WithBastionGateway(gw)`（仅非 nil 时条件注册 `run_huawei_readonly_cli`，保证原 8 工具测试零破坏），在 `internal/mcp/tools.go` 实现 `handleRunHuaweiReadonlyCLI`；同步更新 `internal/api/handlers/mcp.go` 补齐 `evaluate_blast_radius` 与 `run_huawei_readonly_cli` 元数据并将 `Protocol` 更新为 `"Streamable HTTP / JSON-RPC 2.0"`，同步更新 `internal/mcp/mcp_test.go` 与 `internal/api/handlers/mcp_test.go`。
- **FR-009（文档与看板同步）**: MUST 同步更新 `AGENTS.md` & `CLAUDE.md`（逐字节一致，记录 `run_huawei_readonly_cli`、白名单红线、单设备 `1+8` 有界队列与脏 Shell 销毁原则），并在 `changelog/v5/spec/README.md` 将 `V1-1B` 勾选 `[x]`。

### Key Entities *(include if feature involves data)*

- **`SSHExecAudit` (`ssh_exec_audits`)**: `ID`、`TraceID`、`ActorType`（`AI_AGENT`/`HUMAN_WEBSSH`）、`ActorID`、`DeviceUID`、`Hostname`、`MgmtIP`、`CommandText`、`ExecStatus`、`CostMs`、`RawOutput`（落库上限 `64KB`）、`ParsedJSON`、`CastFilePath`、`CreatedAt`。
- **`ExecRequest` / `ExecResponse` (`internal/bastion`)**:
  - `ExecRequest`: `DeviceUID`, `Command`, `TraceID`, `CallerID`, `ActorType`（默认 `AI_AGENT`）
  - `ExecResponse`: `AuditID`, `DeviceUID`, `Command`, `Cached`, `CostMs`, `OutputFormat` (`"json" | "text"`), `StructuredOutput`, `RawOutput`, `Truncated`, `TotalLines`, `AIHint`

---

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: 全仓非 `webfs` Go 包通过 `go vet`、`go build` 与 `go test -race -short`。
- **SC-002**: `internal/bastion` 单测覆盖率 `≥ 85%`，所有改动包覆盖率不低于改造前基线。
- **SC-003**: `internal/bastion` 完整覆盖 25+ 白名单正反向用例、`1+8` 队列（6 并发全成功 + 12 并发 Fast-Fail）、`singleflight` 合并与独立取消、15s 缓存、超时脏 Shell 强销毁、8KB 头尾截断，以及真实 Mock SSH Server 端到端冒烟测试。
- **SC-004**: `golangci-lint run --new-from-rev=main --timeout=5m` 零新增告警；`gofmt -l .` 为空；`diff -q AGENTS.md CLAUDE.md` 无差异；`go.mod` 无任何 GPL/AGPL 依赖（仅升级已有 BSD-3 `golang.org/x/sync` 为 direct require）。
- **SC-005**: 全仓零业务 Cypher 门禁继续保持仅命中 `internal/graph/neo4j.go`。
