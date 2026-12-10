# spec 文件模版（`changelog/v5/spec/<v1|v2|v3>/P2_spec_NN_<slug>.md`）

> 本模版供 P2 (`ArgusNet` — 基于 `NetworkDigitalTwinPlatform main` 演进) 各分篇 spec 使用，按 `1.0 ~ 1.5 人天` 粒度拆分，可直接接入 `/spec-dev`（前置核查 → `/speckit-specify` → `/speckit-clarify` → `/speckit-plan` → `/speckit-tasks`（人工停点）→ `/speckit-analyze` → `/speckit-implement` → `/speckit-converge`）流程。
> 字段设计原则：§1/§5 供 `specify` 取材（WHAT/WHY），§3/§4/§6 供 `plan` 取材（HOW），§2 供 `tasks` 比对，§8/§9 是 implement 的机器判卷依据。
> 规范依据：`AGENTS.md` (`v2.0.0`)、`CLAUDE.md` (`v2.0.0`)、`.specify/memory/constitution.md` (`v2.0.0`) 与 `docs/spec-kit-execution-guide.md`；排期总盘是 `changelog/v5/spec/README.md`。

---

# spec NN | <模块名> — <一句话标题>

- **状态**：`draft | 冻结待实施 | 实施中 | 已实施（commit xxxxxxx） | 暂缓`
- **篇号顺序**：NN（预估工时：`1.0 ~ 1.5 人天`）
- **对应 PR**：`changelog/v5/spec/README.md` 看板中的 `<PR 编号>`（如 `V1-2A`）
- **上位契约**：<仓内 `docs/` 章节或外部设计引用；本仓未收录外部路径时以本篇冻结契约为准>
- **前置依赖**：<显式列出所有编译/运行时/迁移号前置 `P2_spec_XX`；无则写「无」>
- **下游消费者**：<哪些后续篇消费本篇交付物；无则写「无」>

## 1. 背景与范围

<一段：为什么做、解决什么问题、业务价值。>
<一段：本篇边界——明确哪些子问题留给后续篇。>

<!-- specify 取材：WHAT/WHY -->

## 2. 本篇交付物表

| # | 交付物 | 落位（基于 `NetworkDigitalTwinPlatform main` 真实目录） | 类型 |
|---|---|---|---|
| 1 | <SQL 迁移脚本> | `internal/repository/migrations/0000NN_<name>.{up,down}.sql` | 新增 |
| 2 | <仓储接口与 PG17 实现> | `internal/repository/<name>_repo.go` | 新增/修改 |
| 3 | <核心领域服务/引擎> | `internal/<pkg>/<file>.go` | 新增/修改 |
| 4 | <Gin Handler、错误码、路由挂载与依赖注入> | `internal/api/handlers/<name>.go` + `internal/api/response/response.go` + `internal/api/server.go` + `cmd/server/main.go` | 新增/修改 |
| 5 | <前端页面、API 客户端与侧边栏导航（如涉及）> | `web/src/pages/<Page>.tsx` + `web/src/api/<api>.ts` + `web/src/App.tsx` + `web/src/components/Layout/AppLayout.tsx` | 新增/修改 |

<!-- tasks 比对清单：本表即 feature 边界，多一项少一项都要停下说明 -->

## 3. 数据库设计

<每张新表/改表一节；无数据库变更则明确写「本篇无新增或修改数据表」>

### 3.1 `<table_name>`
- **迁移落位**：`internal/repository/migrations/0000NN_<name>.up.sql` & `.down.sql`（PostgreSQL 17 + `golang-migrate/migrate/v4`，版本号须严格递增）
- **列清单**：主键 `BIGSERIAL` / 业务唯一键、时间列统一 `TIMESTAMPTZ(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3)`、JSON 结构统一 `JSONB NOT NULL DEFAULT '{}'::jsonb` 或 `'[]'::jsonb`（出口严禁 `null`）
- **索引**：命名 `idx_<table>_<col>` / `uk_<table>_<cols>`，高频查询 `JSONB` 配 GIN 索引

## 4. 冻结契约

### 4.1 导出符号（Go 接口、核心结构体与方法签名）
- <严格遵循 Interface-First 与 `NewXxx(...)` 构造函数注入，禁全局变量与 `init()`；核心结构体与防偏移伪代码在此冻结>
- <操作人统一经 `c.Get("currentUser")` 提取 `*auth.CustomClaims`；涉及配置环境变量须在 `internal/config/config.go` `applyEnvOverrides` 中显式注册>

### 4.2 路由契约与 MCP 工具契约
- <路径前缀统一 `/api/v1/...`，复用 `middleware.Auth` 与全局中间件链>
- <响应统一使用 `internal/api/response`：`response.OK(c, data)` / `response.Created(c, data)` / `response.Fail(c, httpCode, errCode, msg)`>
- <若新增 MCP 工具，须同步注册于 `internal/mcp/registry.go`（经 `MCPOption`）与 `internal/api/handlers/mcp.go` 元数据清单，并同步更新 `mcp_test.go` / `handlers/mcp_test.go`>

### 4.3 错误语义
- <沿用 `internal/api/response` 6 位错误码 `HHHMMX`，同时冻结 Go 常量名 `CodeXxx`（模块段：`MM=06` Bastion/WebSSH/手动 CMDB/配置备份、`MM=07` Graph/VPN/BizService/Influx/拓扑画布、`MM=08` 告警治理/IncidentHandler/Outbox/自监控）>
- <外部设备/Webhook/IM 等外部上游 5xx 返回前必须 `c.Set("skip_global_cb", true)` 防击穿全局熔断器>

### 4.4 SQL 契约
- <使用 `pgx/v5` 参数化占位符 `$1, $2...`，UPSERT 使用 `ON CONFLICT (...) DO UPDATE`，聚合查询使用 `COALESCE(..., 0)` 防止空表 `NULL` 扫描错误>

## 5. 行为语义

- <每条可测试的行为：输入 → 输出、边界条件、并发/锁语义（`GraphLock`）、脱敏与容错要求>

## 6. 任务清单（TDD 粒度）

- [ ] T1: <PG17 迁移 SQL（up + down）与仓储层测试先行>
- [ ] T2: <核心业务逻辑实现与单元测试（Mock 外部依赖）>
- [ ] T3: <Handler / 路由 / MCP 工具双端注册与依赖注入>
- [ ] T4: <前端页面、API 客户端与 `AppLayout.tsx` 导航对接（如涉及）>
- [ ] T5: <全量验证：`gofmt` / `go vet` / `go build` / `go test -race` / `golangci-lint` / `web` lint+build>

## 7. 文档同步

- [ ] `AGENTS.md` & `CLAUDE.md`：双端同步更新目录树与模块说明
- [ ] Swagger 注解（`@Router` / `make swagger`）更新 API 文档
- [ ] `changelog/v5/spec/README.md` 看板状态 `[ ]` → `[x]`

## 8. 测试清单

| 测试点 | 落位 | 关键断言 |
|---|---|---|
| <用例名> | `internal/<pkg>/*_test.go` | <具体断言，纯内存/Mock/testcontainers> |

## 9. 验收门

- [ ] `gofmt -l .` 零输出，`go vet ./...` 零告警
- [ ] `go build ./... && go test -race ./...` 全绿（冷克隆需确认 `internal/webfs/dist` 已就绪或注明纯后端范围）
- [ ] `PATH="$(go env GOPATH)/bin:$PATH" golangci-lint run --timeout=5m` 零新增告警
- [ ] §2 交付物逐项核对无遗漏，§8 测试清单逐项落地，新增核心包单测覆盖率 `≥ 80%`
- [ ] PG17 迁移 `.up.sql` 与 `.down.sql` 可逆执行通过
- [ ] 涉及前端时 `cd web && npm run lint && npm run build` 均零错误通过
- [ ] 响应信封与 `HHHMMX` 错误码严格遵循 `internal/api/response`；外部 5xx 已标注 `skip_global_cb`
- [ ] 严禁引入任何 GPL / AGPL 协议代码或依赖

## 10. 可提交节点

- 建议 commit：`feat(<scope>): <一句话>（spec NN，PR <编号>）`
