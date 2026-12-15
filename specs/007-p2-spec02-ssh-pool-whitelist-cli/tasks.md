# Tasks: Bastion 受控执行网关 — AI 专属 SSH 连接池、单设备串行有界队列、华为只读白名单与审计

**Input**: Design documents from `/specs/007-p2-spec02-ssh-pool-whitelist-cli/`  
**Prerequisites**: [plan.md](./plan.md), [spec.md](./spec.md), [research.md](./research.md), [data-model.md](./data-model.md), [contracts/bastion-gateway-contract.md](./contracts/bastion-gateway-contract.md)  
**Source PR Spec**: [P2_spec_02_ssh_pool_whitelist_and_readonly_cli.md](../../changelog/v5/spec/v1/P2_spec_02_ssh_pool_whitelist_and_readonly_cli.md) (`V1-1B`)

**Tests**: 本 PR 严格遵循 TDD（红→绿→重构），每一阶段先编写测试，再实现生产代码，最终确保 `internal/bastion` 覆盖率 `≥ 85%` 且全仓 `-race` 全绿。

---

## Phase 1: Migration, Audit Repository & `MM=06` Error Codes (Priority: P1) 🎯 MVP

**Goal**: 落地 `000023` 审计表迁移、扩展 `BastionRepository` 审计读写/更新/分页过滤双实现，并补齐 `MM=06` 全部错误码。

**Independent Test**: `go test -race -cover ./internal/repository/... ./internal/api/response/...`

- [X] T001 [P] 新增可逆迁移脚本 `internal/repository/migrations/000023_ssh_exec_audits.{up,down}.sql`（对应原 Spec T1）：
  - `ssh_exec_audits` 全部冻结列及 `idx_ssh_audit_trace`、`idx_ssh_audit_dev_time (device_uid, created_at DESC)` 索引；`.down.sql` 逆序可逆回滚。
- [X] T002 [P] 更新 `internal/api/response/response.go`（对应原 Spec T1）：
  - 补充 `MM=06` 错误码：`CodeBastionCommandBlocked (400061)`、`CodeBastionPrivilegeDenied (403062)`、`CodeBastionDeviceOrIPNotFound (404062)`、`CodeBastionDeviceBusy (429061)`、`CodeBastionSSHFailed (500061)`。
- [X] T003 [US3] 在 `internal/repository/bastion_repo_test.go` 追加审计测试（TDD RED）：
  - 覆盖内存与 PG Mock 双实现的 `CreateAudit`（含 `64KB` `raw_output` 截断与 `NormalizeDeviceUID`）、`UpdateAudit`、`GetAuditByID`（含 `ErrBastionAuditNotFound`）、`ListAudits`（按 `trace_id`/`device_uid`/`actor_type`/`exec_status` 过滤及 `limit/offset` 分页与 `total` 统计）。
- [X] T004 [US3] 扩展 `internal/repository/bastion_repo.go` 并新增同包 `internal/repository/bastion_audit_repo.go`（控制单文件 ≤ 800 行），实现 4 个审计方法使 T003 转绿。

---

## Phase 2: Whitelist & Output Cleaner (Priority: P1) 🎯 MVP

**Goal**: 净室实现华为 VRPv8 只读白名单硬拦截与 8KB 通用文本清洗/头尾截断器。

**Independent Test**: `go test -race -cover -run 'TestValidateHuaweiReadonlyCommand|TestCleanAndTruncateOutput' ./internal/bastion/...`

- [X] T005 [P] [US1] 编写 `internal/bastion/whitelist_test.go` 与 `internal/bastion/cleaner_test.go`（TDD RED，对应原 Spec T2）：
  - 白名单 25+ 正反向用例：合法 `display`、`display ... | include/exclude/begin/section`、`ping -c 5 -s 1500 10.0.0.1`、`tracert 10.0.0.1`（`isProbeCmd=true`）；拦截 `\r`/`\n`/`;`/`&&`/`||`、全部禁用写/危险关键字（含大小写变体）、非法管道词、超大 ping `-c 6`/`-s 1501`、无前缀/无过滤 `display bgp routing-table` / `display ipv6 routing-table` / `display ip routing-table`；
  - 清洗截断：剥离 ANSI 转义符、首行回显、尾行 `<sysname>`、`---- More ----`；200 行超 8KB 保留前 80 行 + 省略提示 + 后 40 行并置 `truncated=true`、`totalLines=200`；短文本与超长单行兜底截断。
- [X] T006 [US1] 实现 `internal/bastion/whitelist.go` 与 `internal/bastion/cleaner.go`（对应原 Spec T2），使 T005 转绿且覆盖率 ≥ 90%。

---

## Phase 3: AI-Only SSH Pool, Bounded `1+8` Queue, `singleflight.DoChan` & Gateway (Priority: P1) 🎯 MVP

**Goal**: 净室实现 AI 专属长连接池（含真实 `golang.org/x/crypto/ssh` 拨号器 + 脏 Shell 强销毁）、单设备 `1+8` 有界串行队列、`singleflight.DoChan` 独立取消隔离、15s TTL 缓存、`DeviceLocator`、`OutputParser` 钩子与全路径审计落库。

**Independent Test**: `go test -race -cover ./internal/bastion/...`（覆盖率 ≥ 85%）

- [X] T007 [US2] 升级 `go.mod` 中 `golang.org/x/sync` 为直接依赖（BSD-3），编写 `internal/bastion/pool_test.go` 与 `internal/bastion/gateway_test.go`（TDD RED，对应原 Spec T3）：
  - 单设备 `1+8` 队列：并发 6 条不同命令串行依次全部成功；并发 12 条不同命令第 10~12 条立即 Fast-Fail 返回 `ErrDeviceBusy`；队列等待超时返回 `ErrQueueTimeout`；
  - `singleflight.DoChan`：5 协程同时发同命令仅真实执行 1 次；Caller A 提前取消 `ctx` 不连坐 Caller B；
  - 15s 内存 TTL 缓存：同命令 15s 内再发返回 `cached=true` 且写 `CACHE_HIT` 审计；
  - 脏 Shell 强销毁：超时、非用户视图 `[sysname]`、256KB 溢出或断流后原 Shell `Close()` 被调用，下一条命令自动重建干净 Shell 无残余脏字符；
  - 真实 loopback `golang.org/x/crypto/ssh` Mock SSH Server 冒烟测试：覆盖密码与私钥鉴权、`screen-length 0 temporary`、`---- More ----` 自动发 `q`、正常复用与超时销毁重建；
  - `Gateway` 全路径测试：`mgmt_ip_override > GraphDeviceLocator` 优先级、`enforce_readonly_cred` 拒绝 `READ_WRITE`、缺失凭据/设备、`OutputParser` 二元降级（`json` vs `text`）、`ai_hint` 与审计落库校验。
- [X] T008 [US2] 实现 `internal/bastion/pool.go` 与 `internal/bastion/gateway.go`（对应原 Spec T3），使 T007 转绿且 `internal/bastion` 覆盖率 ≥ 85%。

---

## Phase 4: CircuitBreaker Fix, REST Handlers, MCP Auth & `run_huawei_readonly_cli` Tool (Priority: P1)

**Goal**: 补齐外部故障 `skip_global_cb` + `ReleaseHalfOpen` 防死锁、Bastion REST API、`/mcp` + `/mcp/*path` 鉴权与 `run_huawei_readonly_cli` MCP 工具双端同步。

**Independent Test**: `go test -race -cover ./internal/api/middleware/... ./internal/api/handlers/... ./internal/mcp/...`

- [X] T009 [US3] 修改 `internal/api/middleware/circuitbreaker.go` 并补充 `internal/api/middleware/middleware_test.go`（TDD，对应原 Spec T4）：
  - 新增 `State()` 与 `ReleaseHalfOpen()`；
  - `c.Get("skip_global_cb") == true` 时不计失败，且在 `StateHalfOpen` 下释放 `halfOpenPending = false`；
  - 单测覆盖：连续外部 500 带 `skip_global_cb` 不触发熔断；`HalfOpen` 探测期遇到带 `skip_global_cb` 的 500 后释放槽位，后续正常 200 请求成功恢复 `Closed`（无永久 503 死锁）。
- [X] T010 [US3] 编写 `internal/api/handlers/bastion_test.go` 并实现 `internal/api/handlers/bastion.go`（含 Swagger 注解）与 `internal/api/server.go` 路由注册（对应原 Spec T4）：
  - `POST /api/v1/exec/readonly-cli`：全错误码映射（`400061`/`403062`/`404061`/`404062`/`429061`/`500061`），返回 `500061` 前设置 `c.Set("skip_global_cb", true)`；
  - `GET /api/v1/bastion/audits`：分页查询与 4 过滤参数（`trace_id`/`device_uid`/`actor_type`/`exec_status`）。
- [X] T011 [US3] 升级 MCP 工具注册与元数据双端同步及 `main.go` 装配（对应原 Spec T4）：
  - `internal/mcp/registry.go` & `tools.go`：升级 `NewNetworkTwinServer(..., opts ...MCPOption)` + `WithBastionGateway(gw)`，条件注册 `run_huawei_readonly_cli`（保证既有 4 参数调用与原 8 工具测试零破坏）；
  - `internal/mcp/mcp_test.go`：保留原 8 工具测试，新增 `run_huawei_readonly_cli` 透传、缺参校验与 `actor_type=AI_AGENT` 审计单测；
  - `internal/api/handlers/mcp.go` & `mcp_test.go`：补齐存量缺失的 `evaluate_blast_radius` 与新增 `run_huawei_readonly_cli`（共 9 工具），更新 `Protocol` 为 `"Streamable HTTP / JSON-RPC 2.0"`；
  - `cmd/server/main.go`：装配 `bastion.NewGateway(...)`（`defer bastionGW.Close()`），注入 `HandlerDeps` 与 `NewNetworkTwinServer(..., intmcp.WithBastionGateway(bastionGW))`，并同时对 `/mcp` 与 `/mcp/*path` 挂载 `middleware.Auth(cfg.Auth)`。

---

## Phase 5: Docs Sync, Full Gates & Acceptance Report (Priority: P2)

- [X] T012 [P] 同步文档（对应原 Spec §7）：
  - 更新 `AGENTS.md` & `CLAUDE.md`（逐字节一致）：记录 `run_huawei_readonly_cli` MCP 工具、白名单红线、单设备 `1+8` 有界串行队列参数与脏 Shell 销毁原则；
  - 更新 `changelog/v5/spec/README.md`：`V1-1B`（篇号 02）状态由 `[ ]` 更新为 `[x]`。
- [X] T013 运行全量静态检查与竞态测试（对应原 Spec T5 & §9）：
  - `gofmt -l .`、`diff -q AGENTS.md CLAUDE.md`、零业务 Cypher `grep`、单文件行数核查、`go.mod` 合规核查（零 GPL/AGPL）；
  - 非 `webfs` 全仓 `go vet`、`go build`、`go test -race -short`；
  - 核查 `internal/bastion` 覆盖率 `≥ 85%` 及所有修改包覆盖率 ≥ 基线；
  - `golangci-lint run --new-from-rev=main --timeout=5m` 零新增告警；
  - 输出 Spec 级验收报告（注明 `webfs/dist` / PG17 实机 `000023` 迁移 / `swag` CLI 补验项，并按“文档与代码分开、代码按职责拆分”规划后续建议 commit 清单）。

---

## Dependencies & Execution Order

- **Phase 1 (T001, T002, T003 → T004)** → **Phase 2 (T005 → T006)** → **Phase 3 (T007 → T008)** → **Phase 4 (T009, T010, T011)** → **Phase 5 (T012 → T013)**
- T003 / T005 / T007 / T009 / T010 严格先测后写（TDD 红→绿）。
