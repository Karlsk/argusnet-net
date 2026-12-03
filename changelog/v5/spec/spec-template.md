# spec 文件模版（`spec/<v1|v2|v3>/P2_spec_NN_<slug>.md`）

> 本模版供 P2 (`ArgusNet` — 基于 `NetworkDigitalTwinPlatform main` 演进) 各分篇 spec 使用，按 `1.0 ~ 1.5 人天` 粒度拆分，可直接接入 `/spec-dev`（`/speckit-specify` → `/speckit-plan` → `/speckit-tasks` → implement）流程。
> 字段设计原则：§1/§5 供 `specify` 取材（WHAT/WHY），§3/§4/§6 供 `plan` 取材（HOW），§2 供 `tasks` 比对，§8/§9 是 implement 的机器判卷依据。
> 上位契约指 `设计文档/P2_网络运维基础平台_DDD.md` 与 `设计文档/网络运维基础平台/00~03`；排期总盘是 `spec/README.md`。

---

# spec NN | <模块名> — <一句话标题>

- **状态**：`draft | 冻结待实施 | 实施中 | 已实施（commit xxxxxxx） | 暂缓`
- **篇号顺序**：NN（预估工时：`1.0 ~ 1.5 人天`）
- **对应 PR**：`spec/README.md` 看板中的 `<PR 编号>`（如 `V1-1A`）
- **上位契约**：<如 `设计文档/网络运维基础平台/03_内嵌SSH受控网关与WebSSH终端详细设计.md` §2-§3；PRD §3.1>
- **前置依赖**：<如 `P2_spec_01_xxx`；无则写「无」>
- **下游消费者**：<哪些后续篇消费本篇交付物；无则写「无」>

## 1. 背景与范围

<一段：为什么做、解决什么问题、业务价值。引用上位契约章节号。>
<一段：本篇边界——明确哪些子问题留给后续篇。>

<!-- specify 取材：WHAT/WHY -->

## 2. 本篇交付物表

| # | 交付物 | 落位（基于 `NetworkDigitalTwinPlatform main` 真实目录） | 类型 |
|---|---|---|---|
| 1 | <SQL 迁移脚本> | `internal/repository/migrations/0000NN_<name>.{up,down}.sql` | 新增 |
| 2 | <仓储接口与 PG17 实现> | `internal/repository/<name>_repo.go` | 新增/修改 |
| 3 | <核心领域服务/引擎> | `internal/<pkg>/<file>.go` | 新增/修改 |
| 4 | <Gin Handler 与路由挂载> | `internal/api/handlers/<name>.go` + `internal/api/server.go` | 新增/修改 |
| 5 | <启动依赖注入与配置> | `cmd/server/main.go` + `internal/config/config.go` | 修改 |

<!-- tasks 比对清单：本表即 feature 边界，多一项少一项都要停下说明 -->

## 3. 数据库设计

<每张新表/改表一节；无数据库变更则明确写「本篇无新增或修改数据表」>

### 3.1 `<table_name>`
- **迁移落位**：`internal/repository/migrations/0000NN_<name>.up.sql` & `.down.sql`（PostgreSQL 17 + `golang-migrate`）
- **列清单**：主键 `BIGSERIAL` / 业务唯一键、时间列统一 `TIMESTAMPTZ(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3)`、JSON 结构统一 `JSONB NOT NULL DEFAULT '{}'::jsonb` 或 `'[]'::jsonb`（出口严禁 `null`）
- **索引**：命名 `idx_<table>_<col>` / `uk_<table>_<cols>`，高频查询 `JSONB` 配 GIN 索引

## 4. 冻结契约

### 4.1 导出符号（Go 接口与核心方法签名）
- <严格遵循既有依赖注入与薄接口规范，通过 `NewXxx(...)` 构造函数注入，不用全局变量与 `init()`>

### 4.2 路由契约与 MCP 工具契约
- <路径前缀统一 `/api/v1/...`，复用 `middleware.Auth` 与全局中间件链>
- <响应统一使用 `internal/api/response`：`response.OK(c, data)` / `response.Created(c, data)` / `response.Fail(c, httpCode, errCode, msg)`>

### 4.3 错误语义
- <沿用 `internal/api/response` 6 位错误码 `HHHMMX`（新增模块段：`MM=06 Bastion`、`MM=07 Graph/VPN`、`MM=08 AlertHandler`）>

### 4.4 SQL 契约
- <使用 `pgx/v5` 参数化占位符 `$1, $2...`，UPSERT 使用 `ON CONFLICT (...) DO UPDATE`>

## 5. 行为语义

- <每条可测试的行为：输入 → 输出、边界条件、并发/锁语义、脱敏与容错要求>

## 6. 任务清单（TDD 粒度）

- [ ] T1: <PG17 迁移 SQL（up + down）与仓储层测试先行>
- [ ] T2: <核心业务逻辑实现与单元测试（Mock 外部依赖）>
- [ ] T3: <Handler / 路由 / MCP 工具注册与依赖注入>
- [ ] T4: <前端组件/页面对接（如涉及）>
- [ ] T5: <集成验证：`make build && make test && make lint` 全绿>

## 7. 文档同步

- [ ] `CLAUDE.md` / `AGENTS.md`：更新目录树与模块说明
- [ ] Swagger 注解（`@Router` / `swag init`）更新 API 文档
- [ ] `spec/README.md` 看板状态 `[ ]` → `[x]`

## 8. 测试清单

| 测试点 | 落位 | 关键断言 |
|---|---|---|
| <用例名> | `internal/<pkg>/*_test.go` | <具体断言，纯内存/Mock/testcontainers> |

## 9. 验收门

- [ ] `go build ./... && go test -race ./...` 全绿
- [ ] `golangci-lint run` 零新增告警
- [ ] §2 交付物逐项核对无遗漏
- [ ] §8 测试清单逐项落地，新增核心包单测覆盖率 `≥ 80%`
- [ ] PG17 迁移 `.up.sql` 与 `.down.sql` 可逆执行通过
- [ ] 响应信封与 `HHHMMX` 错误码严格遵循 `internal/api/response`
- [ ] 严禁引入任何 GPL / AGPL 协议代码或依赖

## 10. 可提交节点

- 建议 commit：`feat(<scope>): <一句话>（spec NN，PR <编号>）`
